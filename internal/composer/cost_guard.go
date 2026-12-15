package composer

import (
	"context"
	"sync"
	"time"

	"github.com/rs/zerolog"
)

// CostGuard throttles composer evaluation if a cycle exceeds maxEvalMillis.
type CostGuard struct {
	log              zerolog.Logger
	maxEvalMillis    int64
	throttleDuration time.Duration
	throttleUntil    time.Time
	mu               sync.Mutex
}

// NewCostGuard constructs a CostGuard (default 5000ms, 1h throttle).
func NewCostGuard(maxEvalMillis int64, throttleHours int, log zerolog.Logger) *CostGuard {
	if maxEvalMillis <= 0 {
		maxEvalMillis = 5000
	}
	if throttleHours <= 0 {
		throttleHours = 1
	}
	return &CostGuard{
		log:              log,
		maxEvalMillis:    maxEvalMillis,
		throttleDuration: time.Duration(throttleHours) * time.Hour,
	}
}

// IsThrottled returns true if CostGuard is currently throttling composer evaluation.
func (g *CostGuard) IsThrottled() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return time.Now().Before(g.throttleUntil)
}

// Wrap executes fn and throttles future calls if duration exceeds maxEvalMillis.
func (g *CostGuard) Wrap(_ context.Context, fn func() ([]FiredSignal, error)) ([]FiredSignal, error) {
	if g.IsThrottled() {
		return nil, nil
	}

	start := time.Now()
	sigs, err := fn()
	elapsed := time.Since(start).Milliseconds()

	if elapsed > g.maxEvalMillis {
		g.mu.Lock()
		g.throttleUntil = time.Now().Add(g.throttleDuration)
		g.mu.Unlock()
		g.log.Warn().Int64("elapsed_ms", elapsed).Msg("composer throttled for 1 hour")
	}

	return sigs, err
}
