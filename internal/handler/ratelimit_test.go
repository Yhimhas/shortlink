package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"shortlink/internal/shortener"
)

// setupWithLimit 建一个创建限流为 limit 次/分钟的测试路由。
func setupWithLimit(t *testing.T, limit int) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := New(shortener.NewMemoryStore())
	h.limiter = newRateLimiter(limit, time.Minute)
	h.RegisterRoutes(r)
	return r
}

// postCreateFrom 以指定来源 IP 发一次建链接请求，返回状态码。
func postCreateFrom(t *testing.T, r *gin.Engine, ip, body string) int {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/links", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = ip + ":1234"
	r.ServeHTTP(w, req)
	return w.Code
}

// TestRateLimiterWindow 第 4 周：限流器本身——窗口内超限拒绝，
// 窗口滚过去后重新放行。
func TestRateLimiterWindow(t *testing.T) {
	l := newRateLimiter(2, time.Minute)
	now := time.Now()
	if !l.allow("1.1.1.1", now) || !l.allow("1.1.1.1", now) {
		t.Fatal("first two in window: want allow")
	}
	if l.allow("1.1.1.1", now) {
		t.Fatal("third in window: want deny")
	}
	if !l.allow("1.1.1.1", now.Add(61*time.Second)) {
		t.Fatal("next window: want allow")
	}
}

// TestCreateRateLimit 第 4 周：同一个 IP 1 分钟内建 3 条，
// 前 3 条 201，第 4 条 429 并带 Retry-After。
func TestCreateRateLimit(t *testing.T) {
	r := setupWithLimit(t, 3)
	for i := 0; i < 3; i++ {
		if code := postCreateFrom(t, r, "192.0.2.1", `{"url":"https://example.com/x"}`); code != http.StatusCreated {
			t.Fatalf("attempt %d: want 201, got %d", i, code)
		}
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/links", strings.NewReader(`{"url":"https://example.com/x"}`))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "192.0.2.1:1234"
	r.ServeHTTP(w, req)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("4th attempt: want 429, got %d", w.Code)
	}
	if w.Header().Get("Retry-After") == "" {
		t.Fatal("429: want Retry-After header")
	}
	if !strings.Contains(w.Body.String(), "频繁") {
		t.Fatalf("429 body: want 频繁提示, got %s", w.Body.String())
	}
}

// TestCreateRateLimitIsPerIP 第 4 周：限流按 IP 算，
// A 到了上限也不影响 B。
func TestCreateRateLimitIsPerIP(t *testing.T) {
	r := setupWithLimit(t, 2)
	for i := 0; i < 2; i++ {
		if code := postCreateFrom(t, r, "192.0.2.1", `{"url":"https://example.com/a"}`); code != http.StatusCreated {
			t.Fatalf("A attempt %d: want 201, got %d", i, code)
		}
	}
	if code := postCreateFrom(t, r, "192.0.2.1", `{"url":"https://example.com/a"}`); code != http.StatusTooManyRequests {
		t.Fatalf("A 3rd: want 429, got %d", code)
	}
	if code := postCreateFrom(t, r, "203.0.113.9", `{"url":"https://example.com/b"}`); code != http.StatusCreated {
		t.Fatalf("B: want 201, got %d", code)
	}
}
