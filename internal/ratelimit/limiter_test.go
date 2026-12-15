package ratelimit

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTokenBucketTryAcquireAndWait(t *testing.T) {
	lim := NewLimiter(2, 100.0)
	assert.True(t, lim.TryAcquire())
	assert.True(t, lim.TryAcquire())
	assert.False(t, lim.TryAcquire())

	require.NoError(t, lim.Wait(context.Background()))

	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Nanosecond)
	defer cancel()
	limSlow := NewLimiter(1, 0.01)
	assert.True(t, limSlow.TryAcquire())
	err := limSlow.Wait(ctx)
	assert.Error(t, err)
}
