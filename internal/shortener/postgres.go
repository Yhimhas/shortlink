// PostgresStore 用 Postgres 实现 shortener.Store 接口。
// 第 2 周的内容：落库 + 迁移 SQL。handler 不用改，
// 因为它只依赖 Store 接口，不关心背后是内存还是数据库。
package shortener

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

//go:embed migrations/0001_create_links.sql
var migration0001SQL string

//go:embed migrations/0002_create_click_events.sql
var migration0002SQL string

// linkModel 是 links 表的 GORM 模型。
// 和 Store 返回的 Link 分开：HTTP 层看到的结构不变，
// 表长什么样、字段叫什么只影响这一层。
type linkModel struct {
	Code      string    `gorm:"primaryKey;size:64"`
	URL       string    `gorm:"not null"`
	Clicks    int64     `gorm:"not null;default:0"`
	CreatedAt time.Time `gorm:"not null;default:now()"`
}

// clickEventModel 是 click_events 表的 GORM 模型（第 3 周）。
type clickEventModel struct {
	ID        int64     `gorm:"primaryKey;autoIncrement"`
	Code      string    `gorm:"not null;size:64"`
	ClickedAt time.Time `gorm:"not null;default:now()"`
}

// TableName 指定表名。
func (clickEventModel) TableName() string { return "click_events" }

// TableName 指定表名，不然 GORM 会按复数规则猜成 link_models。
func (linkModel) TableName() string { return "links" }

func (m *linkModel) toLink() *Link {
	return &Link{Code: m.Code, URL: m.URL, Clicks: m.Clicks, CreatedAt: m.CreatedAt}
}

// PostgresStore 用 Postgres 实现 Store 接口。
type PostgresStore struct {
	db *gorm.DB
}

// NewPostgresStore 连上 Postgres，跑完迁移，返回可用的存储。
// dsn 是标准 Postgres 连接串，例如：
//
//	postgres://postgres:dev@localhost:5432/shortlink?sslmode=disable
func NewPostgresStore(ctx context.Context, dsn string) (*PostgresStore, error) {
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		return nil, fmt.Errorf("连接 Postgres 失败: %w", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}
	// 迁移就是执行内嵌的 migrations/0001_create_links.sql 和
	// 0002_create_click_events.sql。建表语句用了 IF NOT EXISTS，
	// 重复跑也不会报错。
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for _, sql := range []string{migration0001SQL, migration0002SQL} {
		if _, err := sqlDB.ExecContext(ctx, sql); err != nil {
			return nil, fmt.Errorf("跑迁移失败: %w", err)
		}
	}
	return &PostgresStore{db: db}, nil
}

// Close 关闭连接池，服务退出前调用。
func (s *PostgresStore) Close() error {
	sqlDB, err := s.db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}

// isConflict 判断是不是唯一键冲突（短码已被占用）。
// Postgres 的唯一违反错误码是 23505。
func isConflict(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func (s *PostgresStore) Create(url, code string) (*Link, error) {
	custom := code != "" // 用户自己传了短码，撞了就直接报冲突，不重试
	for attempt := 0; attempt < 5; attempt++ {
		if code == "" {
			var err error
			code, err = NewCode()
			if err != nil {
				return nil, err
			}
		}
		m := &linkModel{Code: code, URL: url}
		if err := s.db.Create(m).Error; err != nil {
			if !isConflict(err) {
				return nil, err
			}
			if custom {
				return nil, ErrConflict
			}
			code = "" // 自动生成的码极小概率撞了，换一个再试
			continue
		}
		return m.toLink(), nil
	}
	return nil, errors.New("生成短码多次冲突，请重试")
}

func (s *PostgresStore) Resolve(code string) (*Link, error) {
	// 点击数 +1 用一条 UPDATE 完成（clicks = clicks + 1），
	// 不先读再写：并发跳转也不会把点击数算丢。
	res := s.db.Model(&linkModel{}).Where("code = ?", code).
		UpdateColumn("clicks", gorm.Expr("clicks + 1"))
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, ErrNotFound
	}
	// 第 3 周：跳转成功后记一条点击事件（按天统计用）。
	// 事件写入失败也不影响跳转本身的计数，记个错就继续。
	if err := s.db.Create(&clickEventModel{Code: code}).Error; err != nil {
		return nil, fmt.Errorf("记录点击事件失败: %w", err)
	}
	return s.Get(code)
}

func (s *PostgresStore) Get(code string) (*Link, error) {
	var m linkModel
	if err := s.db.Where("code = ?", code).First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return m.toLink(), nil
}

// Stats 返回链接总数和点击总数（点击总数是 links.clicks 之和）。
func (s *PostgresStore) Stats() (int64, int64, error) {
	var totalLinks int64
	if err := s.db.Model(&linkModel{}).Count(&totalLinks).Error; err != nil {
		return 0, 0, err
	}
	var totalClicks int64
	// 空表时 SUM 是 NULL，COALESCE 兜底成 0。
	if err := s.db.Model(&linkModel{}).
		Select("COALESCE(SUM(clicks), 0)").Scan(&totalClicks).Error; err != nil {
		return 0, 0, err
	}
	return totalLinks, totalClicks, nil
}

// DailyClicks 返回最近 days 天每天的点击数，含 0 的天，按日期从旧到新。
func (s *PostgresStore) DailyClicks(days int) ([]DailyClicks, error) {
	days = normalizeDays(days)
	// 从 N-1 天前的 0 点开始算，覆盖整整 days 天。
	start := time.Now().AddDate(0, 0, -(days - 1))
	start = time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, start.Location())
	type row struct {
		Day    time.Time
		Clicks int64
	}
	var rows []row
	if err := s.db.Model(&clickEventModel{}).
		Select("DATE(clicked_at) AS day, COUNT(*) AS clicks").
		Where("clicked_at >= ?", start).
		Group("day").Order("day").Scan(&rows).Error; err != nil {
		return nil, err
	}
	byDay := make(map[string]int64, len(rows))
	for _, r := range rows {
		byDay[r.Day.Format("2006-01-02")] = r.Clicks
	}
	return fillDays(byDay, days), nil
}

// List 按创建时间从新到旧列出链接，最多 limit 条。
func (s *PostgresStore) List(limit int) ([]*Link, error) {
	if limit <= 0 {
		limit = 100
	}
	var models []linkModel
	if err := s.db.Order("created_at DESC, code DESC").Limit(limit).Find(&models).Error; err != nil {
		return nil, err
	}
	links := make([]*Link, 0, len(models))
	for i := range models {
		links = append(links, models[i].toLink())
	}
	return links, nil
}
