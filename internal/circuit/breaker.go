package circuit

import (
	"context"
	"errors"
	"sync"
	"time"
)

// State represents the circuit breaker state.
type State string

const (
	StateClosed   State = "CLOSED"
	StateOpen     State = "OPEN"
	StateHalfOpen State = "HALF_OPEN"
)

// ErrOpen is returned when the circuit breaker rejects calls in the Open state.
var ErrOpen = errors.New("circuit breaker is open")

// Breaker implements Closed -> Open -> HalfOpen protection.
type Breaker struct {
	mu               sync.Mutex
	state            State
	failures         int
	maxFailures      int
	resetTimeout     time.Duration
	lastFailureAt    time.Time
	halfOpenInFlight bool
	nowFn            func() time.Time
}

// NewBreaker constructs a Breaker (defaults: maxFailures=5, resetTimeout=30s).
func NewBreaker(maxFailures int, resetTimeout time.Duration) *Breaker {
	if maxFailures <= 0 {
		maxFailures = 5
	}
	if resetTimeout <= 0 {
		resetTimeout = 30 * time.Second
	}
	return &Breaker{
		state:        StateClosed,
		maxFailures:  maxFailures,
		resetTimeout: resetTimeout,
		nowFn:        time.Now,
	}
}

// State returns the current effective circuit state.
func (b *Breaker) State() State {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state == StateOpen && b.nowFn().Sub(b.lastFailureAt) >= b.resetTimeout {
		b.state = StateHalfOpen
		b.halfOpenInFlight = false
	}
	return b.state
}

// Reset clears failure state and returns the breaker to Closed.
func (b *Breaker) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.failures = 0
	b.state = StateClosed
	b.lastFailureAt = time.Time{}
	b.halfOpenInFlight = false
}

// Execute runs fn if the circuit permits it; HalfOpen allows one probe request.
func (b *Breaker) Execute(ctx context.Context, fn func(context.Context) error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}

	b.mu.Lock()
	if b.state == StateOpen {
		if b.nowFn().Sub(b.lastFailureAt) >= b.resetTimeout {
			b.state = StateHalfOpen
			b.halfOpenInFlight = false
		} else {
			b.mu.Unlock()
			return ErrOpen
		}
	}
	isHalfOpen := b.state == StateHalfOpen
	if isHalfOpen {
		if b.halfOpenInFlight {
			b.mu.Unlock()
			return ErrOpen
		}
		b.halfOpenInFlight = true
	}
	b.mu.Unlock()

	err := fn(ctx)

	b.mu.Lock()
	defer b.mu.Unlock()
	if isHalfOpen {
		b.halfOpenInFlight = false
	}
	if err != nil {
		b.failures++
		b.lastFailureAt = b.nowFn()
		if isHalfOpen || b.failures >= b.maxFailures {
			b.state = StateOpen
		}
		return err
	}
	b.failures = 0
	b.state = StateClosed
	return nil
}
