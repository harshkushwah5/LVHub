package realtime

import (
	"context"
	"time"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/eventbus"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// SymbolSpec identifies an exchange symbol/token pair to stream.
type SymbolSpec struct {
	Exchange string `mapstructure:"exchange"`
	Symbol   string `mapstructure:"symbol"`
	Token    string `mapstructure:"token"`
}

// PriceFeed polls Angel One quotes at a fixed interval, stores price_ticks, and publishes EventPriceTick.
type PriceFeed struct {
	angel    *clients.AngelClient
	bus      *eventbus.EventBus
	pgBus    *eventbus.PGBus
	store    *storage.Store
	symbols  []SymbolSpec
	interval time.Duration
	log      zerolog.Logger
}

// NewPriceFeed constructs a PriceFeed (default 1s polling interval).
func NewPriceFeed(
	angel *clients.AngelClient,
	bus *eventbus.EventBus,
	pgBus *eventbus.PGBus,
	store *storage.Store,
	symbols []SymbolSpec,
	interval time.Duration,
	log zerolog.Logger,
) *PriceFeed {
	if interval <= 0 {
		interval = time.Second
	}
	return &PriceFeed{
		angel:    angel,
		bus:      bus,
		pgBus:    pgBus,
		store:    store,
		symbols:  symbols,
		interval: interval,
		log:      log,
	}
}

// Start runs the quote polling loop until ctx is cancelled.
func (pf *PriceFeed) Start(ctx context.Context) {
	ticker := time.NewTicker(pf.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pf.PollOnce(ctx)
		}
	}
}

// PollOnce fetches one quote per symbol, persists to price_ticks, and fans out events.
func (pf *PriceFeed) PollOnce(ctx context.Context) {
	if pf.angel == nil {
		return
	}
	for _, spec := range pf.symbols {
		if ctx.Err() != nil {
			return
		}
		q, err := pf.angel.GetQuote(ctx, spec.Exchange, spec.Symbol, spec.Token)
		if err != nil {
			pf.log.Warn().Err(err).Str("symbol", spec.Symbol).Msg("price feed quote error")
			continue
		}
		if pf.store != nil {
			_ = pf.store.InsertPriceTick(ctx, spec.Symbol, q.LTP, 0, 0, 0)
		}
		ev := eventbus.NewPriceTickEvent(spec.Symbol, q.LTP, 0)
		if pf.bus != nil {
			_ = pf.bus.Publish(ctx, ev)
		}
		if pf.pgBus != nil {
			_ = pf.pgBus.Publish(ctx, string(eventbus.EventPriceTick), ev.Payload)
		}
	}
}
