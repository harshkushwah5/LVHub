package circuit

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBreakerClosedOpenHalfOpenClosed(t *testing.T) {
	now := time.Unix(1000, 0)
	b := NewBreaker(5, 30*time.Second)
	b.nowFn = func() time.Time { return now }

	failErr := errors.New("boom")
	for i := 0; i < 5; i++ {
		err := b.Execute(context.Background(), func(ctx context.Context) error { return failErr })
		require.ErrorIs(t, err, failErr)
	}
	assert.Equal(t, StateOpen, b.State())

	// Blocked while open
	err := b.Execute(context.Background(), func(ctx context.Context) error { return nil })
	require.ErrorIs(t, err, ErrOpen)

	// Advance past resetTimeout -> HalfOpen -> success closes
	now = now.Add(31 * time.Second)
	assert.Equal(t, StateHalfOpen, b.State())
	err = b.Execute(context.Background(), func(ctx context.Context) error { return nil })
	require.NoError(t, err)
	assert.Equal(t, StateClosed, b.State())
}
