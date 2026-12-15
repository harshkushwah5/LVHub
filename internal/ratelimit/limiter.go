package ratelimit

import (
	"context"
	"sync"
	"time"
)

// Limiter is a thread-safe token bucket rate limiter.
type Limiter struct {
	mu         sync.Mutex
	maxTokens  float64
	tokens     float64
	refillRate float64 // tokens per second
	lastRefill time.Time
	nowFn      func() time.Time
}

// NewLimiter creates a token bucket limiter with maxTokens capacity and refillRate tokens/sec.
func NewLimiter(maxTokens int, refillRate float64) *Limiter {
	if maxTokens <= 0 {
		maxTokens = 1
	}
	if refillRate <= 0 {
		refillRate = 1
	}
	now := time.Now()
	return &Limiter{
		maxTokens:  float64(maxTokens),
		tokens:     float64(maxTokens),
		refillRate: refillRate,
		lastRefill: now,
		nowFn:      time.Now,
	}
}

func (l *Limiter) refillLocked(now time.Time) {
	elapsed := now.Sub(l.lastRefill).Seconds()
	if elapsed > 0 {
		l.tokens += elapsed * l.refillRate
		if l.tokens > l.maxTokens {
			l.tokens = l.maxTokens
		}
		l.lastRefill = now
	}
}

// TryAcquire attempts to consume one token without blocking.
func (l *Limiter) TryAcquire() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.refillLocked(l.nowFn())
	if l.tokens >= 1.0 {
		l.tokens -= 1.0
		return true
	}
	return false
}

// Wait blocks until a token is acquired or ctx is cancelled.
func (l *Limiter) Wait(ctx context.Context) error {
	for {
		l.mu.Lock()
		now := l.nowFn()
		l.refillLocked(now)
		if l.tokens >= 1.0 {
			l.tokens -= 1.0
			l.mu.Unlock()
			return nil
		}
		waitDur := time.Duration(((1.0 - l.tokens) / l.refillRate) * float64(time.Second))
		if waitDur < time.Millisecond {
			waitDur = time.Millisecond
		}
		l.mu.Unlock()

		timer := time.NewTimer(waitDur)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
