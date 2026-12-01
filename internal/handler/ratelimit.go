// 限流中间件（第 4 周）：同一个 IP 在 1 分钟内最多新建 10 条短链接，
// 超了返回 429。只限 POST /api/links，跳转和查统计不限，
// 正常分享链接不会受影响。
package handler

import (
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// 每分钟每个 IP 最多新建短链接的次数。
const createLimitPerMinute = 10

// rateLimiter 固定窗口限流：每个 IP 一个窗口内最多放行 limit 次。
type rateLimiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	clients map[string]*rateClient
}

type rateClient struct {
	count       int
	windowStart time.Time
}

func newRateLimiter(limit int, window time.Duration) *rateLimiter {
	return &rateLimiter{limit: limit, window: window, clients: make(map[string]*rateClient)}
}

// allow 同一个 IP 在当前窗口内还有余量就放行并计数，否则拒绝。
// now 由调用方传入，方便测试里拨时间验证窗口滚动。
func (l *rateLimiter) allow(ip string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	// 顺手清掉窗口已过期的旧记录，避免 map 一直变大。
	for k, c := range l.clients {
		if now.Sub(c.windowStart) >= l.window {
			delete(l.clients, k)
		}
	}
	c, ok := l.clients[ip]
	if !ok {
		l.clients[ip] = &rateClient{count: 1, windowStart: now}
		return true
	}
	if now.Sub(c.windowStart) >= l.window {
		c.count = 1
		c.windowStart = now
		return true
	}
	if c.count >= l.limit {
		return false
	}
	c.count++
	return true
}

// limitCreate 是 POST /api/links 的限流中间件，超了返回 429。
func (h *Handler) limitCreate(c *gin.Context) {
	if !h.limiter.allow(c.ClientIP(), time.Now()) {
		c.Header("Retry-After", "60")
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "创建太频繁，请稍后再试"})
		c.Abort()
		return
	}
	c.Next()
}
