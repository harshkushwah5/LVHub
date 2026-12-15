package paper

import (
	"context"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/eventbus"
)

// Subscriber listens to EventPriceTick events on EventBus and forwards ticks to Trader.
type Subscriber struct {
	trader *Trader
	bus    *eventbus.EventBus
	log    zerolog.Logger
}

// NewSubscriber constructs a tick Subscriber.
func NewSubscriber(trader *Trader, bus *eventbus.EventBus, log zerolog.Logger) *Subscriber {
	return &Subscriber{trader: trader, bus: bus, log: log}
}

// Start subscribes to EventPriceTick until ctx is cancelled.
func (s *Subscriber) Start(ctx context.Context) {
	if s.bus == nil || s.trader == nil {
		<-ctx.Done()
		return
	}
	ch := s.bus.Subscribe(eventbus.EventPriceTick, 200)
	defer s.bus.Unsubscribe(eventbus.EventPriceTick, ch)

	for {
		select {
		case <-ctx.Done():
			return
		case evt, ok := <-ch:
			if !ok {
				return
			}
			symbol, _ := evt.Payload["symbol"].(string)
			premium, _ := evt.Payload["ltp"].(float64)
			spot, _ := evt.Payload["underlying_spot"].(float64)
			iv, _ := evt.Payload["iv"].(float64)
			if symbol == "" || premium == 0 {
				continue
			}
			s.trader.OnTick(ctx, symbol, premium, spot, iv)
		}
	}
}
