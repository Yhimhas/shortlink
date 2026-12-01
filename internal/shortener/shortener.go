// Package shortener 实现短链接的核心逻辑：短码生成和链接存储。
// 第 1 周只做内存存储，Store 接口留好，第 2 周换成 Postgres 时
// handler 一行都不用改。
package shortener

import (
	"crypto/rand"
	"errors"
	"math/big"
	"sort"
	"sync"
	"time"
)

const alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

var (
	// ErrNotFound 短码不存在。
	ErrNotFound = errors.New("short code not found")
	// ErrConflict 短码已被占用（第 2 周自定义短码时用）。
	ErrConflict = errors.New("short code already exists")
)

// Link 一条短链接记录。
type Link struct {
	Code      string    `json:"code"`
	URL       string    `json:"url"`
	Clicks    int64     `json:"clicks"`
	CreatedAt time.Time `json:"created_at"`
}

// ClickEvent 一次点击事件。第 3 周：每次跳转记一条，
// 用来做按天统计；点击总数仍以 Link.Clicks 为准。
type ClickEvent struct {
	Code      string
	ClickedAt time.Time
}

// DailyClicks 某一天的点击数。
type DailyClicks struct {
	Date   string `json:"date"` // "2006-01-02"
	Clicks int64  `json:"clicks"`
}

// Store 链接存储的接口。第 2 周用 Postgres 实现它。
type Store interface {
	// Create 保存一条链接，code 为空时自动生成。
	Create(url, code string) (*Link, error)
	// Resolve 按短码取出链接，顺便把点击数 +1，并记一条点击事件。
	Resolve(code string) (*Link, error)
	// Get 按短码取出链接，不计点击（给查询接口用）。
	Get(code string) (*Link, error)
	// Stats 返回链接总数和点击总数。
	Stats() (totalLinks, totalClicks int64, err error)
	// DailyClicks 返回最近 days 天每天的点击数（含 0 的天），
	// 按日期从旧到新排。days<=0 时默认 7。
	DailyClicks(days int) ([]DailyClicks, error)
	// List 按创建时间从新到旧列出链接，limit<=0 时默认 100。
	List(limit int) ([]*Link, error)
}

// NewCode 生成一个 6 位 base62 短码。
func NewCode() (string, error) {
	b := make([]byte, 6)
	for i := range b {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return "", err
		}
		b[i] = alphabet[n.Int64()]
	}
	return string(b), nil
}

// MemoryStore 内存实现，供第 1 周本地开发和测试用。
type MemoryStore struct {
	mu     sync.RWMutex
	links  map[string]*Link
	events []ClickEvent
}

// NewMemoryStore 新建一个空的内存存储。
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{links: make(map[string]*Link)}
}

func (s *MemoryStore) Create(url, code string) (*Link, error) {
	if code == "" {
		var err error
		code, err = NewCode()
		if err != nil {
			return nil, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.links[code]; ok {
		return nil, ErrConflict
	}
	l := &Link{Code: code, URL: url, CreatedAt: time.Now()}
	s.links[code] = l
	return l, nil
}

func (s *MemoryStore) Resolve(code string) (*Link, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.links[code]
	if !ok {
		return nil, ErrNotFound
	}
	l.Clicks++
	// 第 3 周：每次跳转记一条点击事件（总数仍以 l.Clicks 为准）。
	s.events = append(s.events, ClickEvent{Code: code, ClickedAt: time.Now()})
	return l, nil
}

func (s *MemoryStore) Get(code string) (*Link, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	l, ok := s.links[code]
	if !ok {
		return nil, ErrNotFound
	}
	return l, nil
}

// Stats 返回链接总数和点击总数（点击总数是各链接 Clicks 之和）。
func (s *MemoryStore) Stats() (int64, int64, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var clicks int64
	for _, l := range s.links {
		clicks += l.Clicks
	}
	return int64(len(s.links)), clicks, nil
}

// DailyClicks 返回最近 days 天每天的点击数，含 0 的天，按日期从旧到新。
func (s *MemoryStore) DailyClicks(days int) ([]DailyClicks, error) {
	days = normalizeDays(days)
	s.mu.RLock()
	defer s.mu.RUnlock()
	byDay := make(map[string]int64, days)
	for _, e := range s.events {
		byDay[e.ClickedAt.Format("2006-01-02")]++
	}
	return fillDays(byDay, days), nil
}

// List 按创建时间从新到旧列出链接，最多 limit 条。
func (s *MemoryStore) List(limit int) ([]*Link, error) {
	if limit <= 0 {
		limit = 100
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	all := make([]*Link, 0, len(s.links))
	for _, l := range s.links {
		all = append(all, l)
	}
	sort.Slice(all, func(i, j int) bool {
		if !all[i].CreatedAt.Equal(all[j].CreatedAt) {
			return all[i].CreatedAt.After(all[j].CreatedAt)
		}
		return all[i].Code > all[j].Code
	})
	if len(all) > limit {
		all = all[:limit]
	}
	return all, nil
}

// normalizeDays 把天数规整到 1-90，<=0 默认 7。
func normalizeDays(days int) int {
	if days <= 0 {
		return 7
	}
	if days > 90 {
		return 90
	}
	return days
}

// fillDays 用 byDay（"2006-01-02" -> 点击数）拼出最近 days 天的序列，
// 从旧到新，缺的天补 0。
func fillDays(byDay map[string]int64, days int) []DailyClicks {
	out := make([]DailyClicks, 0, days)
	today := time.Now()
	for i := days - 1; i >= 0; i-- {
		d := today.AddDate(0, 0, -i).Format("2006-01-02")
		out = append(out, DailyClicks{Date: d, Clicks: byDay[d]})
	}
	return out
}
