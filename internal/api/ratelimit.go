package api

import (
	"sync"

	"github.com/gofiber/fiber/v2"
)

// ClientIP extracts the client IP, honoring CF-Connecting-IP / X-Real-IP when behind Cloudflare.
func ClientIP(c *fiber.Ctx) string {
	if cfIP := c.Get("CF-Connecting-IP"); cfIP != "" {
		return cfIP
	}
	return c.Get("X-Real-IP", c.IP())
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
