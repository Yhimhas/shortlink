// Package handler 是 HTTP 层：只负责解析请求、调 shortener、写响应，
// 不直接碰存储。这样第 2 周换 Postgres 时这里不用动。
package handler

import (
	_ "embed"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"shortlink/internal/shortener"
)

//go:embed admin.html
var adminHTML []byte

// Handler 持有存储依赖，方便测试时换成内存实现。
// limiter 是创建短链接的限流器（第 4 周）。
type Handler struct {
	store   shortener.Store
	limiter *rateLimiter
}

// New 新建 Handler。
func New(store shortener.Store) *Handler {
	return &Handler{store: store, limiter: newRateLimiter(createLimitPerMinute, time.Minute)}
}

// RegisterRoutes 把路由挂到 Gin 引擎上。
func (h *Handler) RegisterRoutes(r *gin.Engine) {
	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	r.POST("/api/links", h.limitCreate, h.createLink)
	r.GET("/api/links", h.listLinks)
	r.GET("/api/links/:code", h.getLink)
	r.GET("/api/stats", h.stats)
	r.GET("/api/stats/daily", h.dailyStats)
	r.GET("/admin", h.adminPage)
	// 注意：/:code 要放在最后，避免抢走上面的 /api/* 路由。
	r.GET("/:code", h.redirect)
}

type createRequest struct {
	URL  string `json:"url" binding:"required"`
	Code string `json:"code"` // 可选：自定义短码，不传就自动生成 6 位
}

func (h *Handler) createLink(c *gin.Context) {
	var req createRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "url 字段必填"})
		return
	}
	if !validURL(req.URL) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "url 必须是 http:// 或 https:// 开头的合法地址"})
		return
	}
	if req.Code != "" && !validCode(req.Code) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "code 只能用字母、数字、- 和 _，1-32 位"})
		return
	}
	link, err := h.store.Create(req.URL, req.Code)
	if err != nil {
		if errors.Is(err, shortener.ErrConflict) {
			c.JSON(http.StatusConflict, gin.H{"error": "短码已被占用"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "生成短链接失败"})
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"code":       link.Code,
		"url":        link.URL,
		"short_url":  shortURL(c, link.Code),
		"clicks":     link.Clicks,
		"created_at": link.CreatedAt,
	})
}

func (h *Handler) getLink(c *gin.Context) {
	link, err := h.store.Get(c.Param("code"))
	if err != nil {
		if errors.Is(err, shortener.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "短码不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"code":       link.Code,
		"url":        link.URL,
		"short_url":  shortURL(c, link.Code),
		"clicks":     link.Clicks,
		"created_at": link.CreatedAt,
	})
}

// stats 返回链接总数和点击总数。
func (h *Handler) stats(c *gin.Context) {
	totalLinks, totalClicks, err := h.store.Stats()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询统计失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"total_links":  totalLinks,
		"total_clicks": totalClicks,
	})
}

// dailyStats 返回最近 N 天每天的点击数。?days=7，默认 7 天。
func (h *Handler) dailyStats(c *gin.Context) {
	days := 7
	if raw := c.Query("days"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			days = n
		}
	}
	daily, err := h.store.DailyClicks(days)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询每日统计失败"})
		return
	}
	if daily == nil {
		daily = []shortener.DailyClicks{}
	}
	c.JSON(http.StatusOK, gin.H{"daily": daily})
}

type linkResponse struct {
	Code      string    `json:"code"`
	URL       string    `json:"url"`
	ShortURL  string    `json:"short_url"`
	Clicks    int64     `json:"clicks"`
	CreatedAt time.Time `json:"created_at"`
}

// listLinks 按创建时间从新到旧列出所有链接，最多 100 条。
func (h *Handler) listLinks(c *gin.Context) {
	links, err := h.store.List(100)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询链接列表失败"})
		return
	}
	items := make([]linkResponse, 0, len(links))
	for _, l := range links {
		items = append(items, linkResponse{
			Code:      l.Code,
			URL:       l.URL,
			ShortURL:  shortURL(c, l.Code),
			Clicks:    l.Clicks,
			CreatedAt: l.CreatedAt,
		})
	}
	c.JSON(http.StatusOK, gin.H{"links": items})
}

// adminPage 返回内嵌的管理页（单文件 HTML，无外部资源，可离线打开）。
func (h *Handler) adminPage(c *gin.Context) {
	c.Data(http.StatusOK, "text/html; charset=utf-8", adminHTML)
}

// redirect 短码跳原链，并把点击数 +1。
func (h *Handler) redirect(c *gin.Context) {
	link, err := h.store.Resolve(c.Param("code"))
	if err != nil {
		if errors.Is(err, shortener.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "短码不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "跳转失败"})
		return
	}
	c.Redirect(http.StatusFound, link.URL)
}

func shortURL(c *gin.Context, code string) string {
	scheme := "http"
	if c.Request.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + c.Request.Host + "/" + code
}

// validURL 只接受 http/https 且带 host 的地址。
func validURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// validCode 自定义短码只允许字母、数字、- 和 _，1-32 位。
func validCode(code string) bool {
	if len(code) < 1 || len(code) > 32 {
		return false
	}
	for _, r := range code {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}
