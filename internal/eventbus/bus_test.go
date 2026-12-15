package eventbus

import (
	"context"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEventBusSubscribePublishUnsubscribeAndOverflow(t *testing.T) {
	bus := New(zerolog.Nop())
	defer bus.Close()

	ch := bus.Subscribe(EventPriceTick, 2)
	require.NoError(t, bus.Publish(context.Background(), NewPriceTickEvent("NIFTY", 24500, 100)))
	require.NoError(t, bus.Publish(context.Background(), NewPriceTickEvent("NIFTY", 24510, 200)))
	// Overflow event (buffer=2) should not block
	require.NoError(t, bus.Publish(context.Background(), NewPriceTickEvent("NIFTY", 24520, 300)))

	ev1 := <-ch
	assert.Equal(t, 24500.0, ev1.Payload["ltp"])
	ev2 := <-ch
	assert.Equal(t, 24510.0, ev2.Payload["ltp"])

	bus.Unsubscribe(EventPriceTick, ch)
	_, ok := <-ch
	assert.False(t, ok)
}
