package api

import (
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/limiter"

	"github.com/harshkushwah5/LVHub/internal/audit"
)

// ClientIP extracts the client IP, honoring X-Real-IP when behind Nginx.
func ClientIP(c *fiber.Ctx) string {
	return c.Get("X-Real-IP", c.IP())
}

// RateLimitMiddleware applies a 60 req/min per-IP rate limit on /api.
func RateLimitMiddleware(auditLog ...*audit.Logger) fiber.Handler {
	var al *audit.Logger
	if len(auditLog) > 0 {
		al = auditLog[0]
	}
	return limiter.New(limiter.Config{
		Max:        60,
		Expiration: 1 * time.Minute,
		KeyGenerator: func(c *fiber.Ctx) string {
			return ClientIP(c)
		},
		LimitReached: func(c *fiber.Ctx) error {
			if al != nil {
				al.Record(c.Context(), "rate_limit_hit", "api:"+ClientIP(c), c.Path(), nil, "denied")
			}
			return c.Status(fiber.StatusTooManyRequests).JSON(fiber.Map{"error": "rate limit exceeded"})
		},
	})
}

// SSERateLimiter restricts each IP to 1 concurrent SSE stream.
type SSERateLimiter struct {
	mu     sync.Mutex
	active map[string]int
}

// NewSSERateLimiter constructs an SSERateLimiter.
func NewSSERateLimiter() *SSERateLimiter {
	return &SSERateLimiter{active: make(map[string]int)}
}

// Acquire returns true if the IP has no active SSE stream.
func (s *SSERateLimiter) Acquire(ip string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active[ip] >= 1 {
		return false
	}
	s.active[ip]++
	return true
}

// Release decrements the active SSE stream count for ip.
func (s *SSERateLimiter) Release(ip string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active[ip] > 0 {
		s.active[ip]--
	}
	if s.active[ip] == 0 {
		delete(s.active, ip)
	}
}
