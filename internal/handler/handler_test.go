package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"shortlink/internal/shortener"
)

func setup(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	New(shortener.NewMemoryStore()).RegisterRoutes(r)
	return r
}

func TestCreateAndRedirect(t *testing.T) {
	r := setup(t)

	// 1. 创建短链接
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/links",
		strings.NewReader(`{"url":"https://example.com/some/long/path"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create: want 201, got %d: %s", w.Code, w.Body.String())
	}
	var created struct {
		Code     string `json:"code"`
		ShortURL string `json:"short_url"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if len(created.Code) != 6 {
		t.Fatalf("code: want 6 chars, got %q", created.Code)
	}

	// 2. 访问短链接应 302 跳回原地址
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/"+created.Code, nil))
	if w.Code != http.StatusFound {
		t.Fatalf("redirect: want 302, got %d", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != "https://example.com/some/long/path" {
		t.Fatalf("redirect: want Location https://example.com/some/long/path, got %q", loc)
	}

	// 3. 跳转一次后，点击数应为 1
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/links/"+created.Code, nil))
	var got struct {
		Clicks int64 `json:"clicks"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Clicks != 1 {
		t.Fatalf("clicks: want 1, got %d", got.Clicks)
	}
}

func TestCreateRejectsBadURL(t *testing.T) {
	r := setup(t)
	for _, bad := range []string{`{"url":"not-a-url"}`, `{"url":"ftp://example.com"}`, `{}`} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/links", strings.NewReader(bad))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("bad url %s: want 400, got %d", bad, w.Code)
		}
	}
}

func TestUnknownCodeIs404(t *testing.T) {
	r := setup(t)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/zzzzzz", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown code: want 404, got %d", w.Code)
	}
}

func TestCreateCustomCode(t *testing.T) {
	r := setup(t)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/links",
		strings.NewReader(`{"url":"https://example.com/x","code":"my-link"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("custom code: want 201, got %d: %s", w.Code, w.Body.String())
	}
	var created struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Code != "my-link" {
		t.Fatalf("custom code: want my-link, got %q", created.Code)
	}

	// 自定义短码也能 302 跳转
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/my-link", nil))
	if w.Code != http.StatusFound {
		t.Fatalf("redirect custom code: want 302, got %d", w.Code)
	}
}

func TestCreateDuplicateCodeIs409(t *testing.T) {
	r := setup(t)
	body := `{"url":"https://example.com/x","code":"dup"}`
	for i, want := range []int{http.StatusCreated, http.StatusConflict} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/links", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("attempt %d: want %d, got %d", i, want, w.Code)
		}
	}
}

func TestCreateInvalidCodeIs400(t *testing.T) {
	r := setup(t)
	for _, code := range []string{"has space", "中文", "a/b", strings.Repeat("a", 33)} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/links",
			strings.NewReader(`{"url":"https://example.com/x","code":"`+code+`"}`))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("code %q: want 400, got %d", code, w.Code)
		}
	}
}

// postLink 帮测试建一条链接，返回它的短码。
func postLink(t *testing.T, r *gin.Engine, body string) string {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/links", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create %s: want 201, got %d: %s", body, w.Code, w.Body.String())
	}
	var created struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	return created.Code
}

// getJSON 对指定路径做 GET 并把 JSON 解到 v 里。
func getJSON(t *testing.T, r *gin.Engine, path string, v any) {
	t.Helper()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s: want 200, got %d: %s", path, w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), v); err != nil {
		t.Fatal(err)
	}
}

// hitRedirect 访问短链接一次（应 302），用来产生点击。
func hitRedirect(t *testing.T, r *gin.Engine, code string) {
	t.Helper()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/"+code, nil))
	if w.Code != http.StatusFound {
		t.Fatalf("redirect %s: want 302, got %d", code, w.Code)
	}
}

// TestStatsReflectsLinksAndClicks 第 3 周：建 2 条链接、
// 其中 1 条跳转 2 次，/api/stats 应为 2 条链接、2 次点击，
// /api/links 应按新建到旧列出。
func TestStatsReflectsLinksAndClicks(t *testing.T) {
	r := setup(t)
	first := postLink(t, r, `{"url":"https://example.com/first","code":"first"}`)
	second := postLink(t, r, `{"url":"https://example.com/second","code":"second"}`)
	hitRedirect(t, r, first)
	hitRedirect(t, r, first)

	var stats struct {
		TotalLinks  int64 `json:"total_links"`
		TotalClicks int64 `json:"total_clicks"`
	}
	getJSON(t, r, "/api/stats", &stats)
	if stats.TotalLinks != 2 || stats.TotalClicks != 2 {
		t.Fatalf("stats: want 2 links / 2 clicks, got %d / %d", stats.TotalLinks, stats.TotalClicks)
	}

	var list struct {
		Links []struct {
			Code   string `json:"code"`
			URL    string `json:"url"`
			Clicks int64  `json:"clicks"`
		} `json:"links"`
	}
	getJSON(t, r, "/api/links", &list)
	if len(list.Links) != 2 {
		t.Fatalf("list: want 2 links, got %d", len(list.Links))
	}
	// 新建的在前
	if list.Links[0].Code != second || list.Links[1].Code != first {
		t.Fatalf("list order: want [second first], got [%s %s]", list.Links[0].Code, list.Links[1].Code)
	}
	if list.Links[1].Clicks != 2 {
		t.Fatalf("first clicks: want 2, got %d", list.Links[1].Clicks)
	}
}

// TestDailyStatsIncludesToday 第 3 周：跳转一次后，
// /api/stats/daily 应有 7 天，今天那天为 1，其余为 0，总和为 1。
func TestDailyStatsIncludesToday(t *testing.T) {
	r := setup(t)
	code := postLink(t, r, `{"url":"https://example.com/x","code":"daily"}`)
	hitRedirect(t, r, code)

	var daily struct {
		Daily []struct {
			Date   string `json:"date"`
			Clicks int64  `json:"clicks"`
		} `json:"daily"`
	}
	getJSON(t, r, "/api/stats/daily?days=7", &daily)
	if len(daily.Daily) != 7 {
		t.Fatalf("daily: want 7 days, got %d", len(daily.Daily))
	}
	today := time.Now().Format("2006-01-02")
	if daily.Daily[6].Date != today {
		t.Fatalf("last day: want %s, got %s", today, daily.Daily[6].Date)
	}
	if daily.Daily[6].Clicks != 1 {
		t.Fatalf("today clicks: want 1, got %d", daily.Daily[6].Clicks)
	}
	var sum int64
	for _, d := range daily.Daily {
		sum += d.Clicks
	}
	if sum != 1 {
		t.Fatalf("daily sum: want 1, got %d", sum)
	}
}

// TestStatsEmpty 空库：统计应为 0/0，每日 7 天全是 0，列表为空数组。
func TestStatsEmpty(t *testing.T) {
	r := setup(t)

	var stats struct {
		TotalLinks  int64 `json:"total_links"`
		TotalClicks int64 `json:"total_clicks"`
	}
	getJSON(t, r, "/api/stats", &stats)
	if stats.TotalLinks != 0 || stats.TotalClicks != 0 {
		t.Fatalf("empty stats: want 0/0, got %d/%d", stats.TotalLinks, stats.TotalClicks)
	}

	var daily struct {
		Daily []struct {
			Date   string `json:"date"`
			Clicks int64  `json:"clicks"`
		} `json:"daily"`
	}
	getJSON(t, r, "/api/stats/daily", &daily)
	if len(daily.Daily) != 7 {
		t.Fatalf("empty daily: want 7 days, got %d", len(daily.Daily))
	}
	for _, d := range daily.Daily {
		if d.Clicks != 0 {
			t.Fatalf("empty daily %s: want 0, got %d", d.Date, d.Clicks)
		}
	}

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/links", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("empty list: want 200, got %d", w.Code)
	}
	if strings.TrimSpace(w.Body.String()) != `{"links":[]}` {
		t.Fatalf("empty list: want {\"links\":[]}, got %s", w.Body.String())
	}
}

// TestAdminPageReturnsHTML 第 3 周：/admin 应返回 200 和内嵌管理页。
func TestAdminPageReturnsHTML(t *testing.T) {
	r := setup(t)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/admin", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("admin: want 200, got %d", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("admin content-type: want text/html, got %q", ct)
	}
	body := w.Body.String()
	for _, want := range []string{"短链接管理", "最近 7 天点击", "新建短链接", "全部短链接"} {
		if !strings.Contains(body, want) {
			t.Fatalf("admin page: missing %q", want)
		}
	}
}
