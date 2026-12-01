package shortener

import (
	"context"
	"os"
	"testing"
)

// testPostgres 连上测试数据库并清空 links 表。
// 需要 TEST_DATABASE_URL（优先）或 DATABASE_URL，
// 没有就跳过：平时 go test ./... 不依赖本地有没有 Postgres。
func testPostgres(t *testing.T) *PostgresStore {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("DATABASE_URL")
	}
	if dsn == "" {
		t.Skip("没有 TEST_DATABASE_URL，跳过 Postgres 集成测试")
	}
	s, err := NewPostgresStore(context.Background(), dsn)
	if err != nil {
		t.Fatalf("连不上测试数据库: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	// 第 3 周：click_events 表也要清掉，不然每日统计会串。
	if err := s.db.Exec("TRUNCATE links, click_events").Error; err != nil {
		t.Fatalf("清空 links/click_events 表失败: %v", err)
	}
	return s
}

func TestPostgresCreateResolveGet(t *testing.T) {
	s := testPostgres(t)

	// 创建
	l, err := s.Create("https://example.com/some/long/path", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Code) != 6 {
		t.Fatalf("code: want 6 chars, got %q", l.Code)
	}

	// 跳转两次，点击数应为 2
	for i := 0; i < 2; i++ {
		if _, err := s.Resolve(l.Code); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Get(l.Code)
	if err != nil {
		t.Fatal(err)
	}
	if got.Clicks != 2 {
		t.Fatalf("clicks: want 2, got %d", got.Clicks)
	}

	// 不存在的短码
	if _, err := s.Get("zzzzzz"); err != ErrNotFound {
		t.Fatalf("unknown code: want ErrNotFound, got %v", err)
	}
	if _, err := s.Resolve("zzzzzz"); err != ErrNotFound {
		t.Fatalf("unknown code resolve: want ErrNotFound, got %v", err)
	}
}

func TestPostgresCustomCodeConflict(t *testing.T) {
	s := testPostgres(t)

	if _, err := s.Create("https://example.com/a", "my-link"); err != nil {
		t.Fatal(err)
	}
	// 同一个自定义短码再建一次，应返回 ErrConflict
	if _, err := s.Create("https://example.com/b", "my-link"); err != ErrConflict {
		t.Fatalf("duplicate custom code: want ErrConflict, got %v", err)
	}
	// 原来那条没被覆盖
	got, err := s.Get("my-link")
	if err != nil {
		t.Fatal(err)
	}
	if got.URL != "https://example.com/a" {
		t.Fatalf("url: want https://example.com/a, got %s", got.URL)
	}
}

// TestPostgresStatsDailyList 第 3 周：点击事件要落进 click_events 表，
// Stats / DailyClicks / List 才能算对。
func TestPostgresStatsDailyList(t *testing.T) {
	s := testPostgres(t)

	a, err := s.Create("https://example.com/a", "aaa")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create("https://example.com/b", "bbb"); err != nil {
		t.Fatal(err)
	}
	// a 跳转 2 次，b 不跳。
	for i := 0; i < 2; i++ {
		if _, err := s.Resolve(a.Code); err != nil {
			t.Fatal(err)
		}
	}

	totalLinks, totalClicks, err := s.Stats()
	if err != nil {
		t.Fatal(err)
	}
	if totalLinks != 2 || totalClicks != 2 {
		t.Fatalf("stats: want 2 links / 2 clicks, got %d / %d", totalLinks, totalClicks)
	}

	daily, err := s.DailyClicks(7)
	if err != nil {
		t.Fatal(err)
	}
	if len(daily) != 7 {
		t.Fatalf("daily: want 7 days, got %d", len(daily))
	}
	var sum int64
	for _, d := range daily {
		sum += d.Clicks
	}
	if sum != 2 {
		t.Fatalf("daily sum: want 2, got %d", sum)
	}
	if daily[6].Clicks != 2 {
		t.Fatalf("today: want 2 clicks, got %d", daily[6].Clicks)
	}

	list, err := s.List(100)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Code != "bbb" || list[1].Code != "aaa" {
		t.Fatalf("list: want [bbb aaa] newest first, got %v", list)
	}
}
