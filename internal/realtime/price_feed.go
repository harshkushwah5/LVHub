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
	angel           *clients.AngelClient
	bus             *eventbus.EventBus
	pgBus           *eventbus.PGBus
	store           *storage.Store
	symbols         []SymbolSpec
	interval        time.Duration
	marketHoursOnly bool
	yahoo           *clients.YahooClient
	lastYahooAt     time.Time
	log             zerolog.Logger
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
		yahoo:    clients.NewYahooClient("", nil),
		log:      log,
	}
}

// SetMarketHoursOnly restricts Start polling to NSE market hours (Mon-Fri 09:15-15:30 IST).
func (pf *PriceFeed) SetMarketHoursOnly(enabled bool) {
	pf.marketHoursOnly = enabled
}

func isNSEMarketHoursIST(now time.Time) bool {
	ist := time.FixedZone("IST", 5*3600+30*60)
	loc := now.In(ist)
	if loc.Weekday() < time.Monday || loc.Weekday() > time.Friday {
		return false
	}
	mins := loc.Hour()*60 + loc.Minute()
	return mins >= 9*60+15 && mins <= 15*60+30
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
			if pf.marketHoursOnly && !isNSEMarketHoursIST(time.Now()) {
				continue
			}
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
			if pf.yahoo != nil && time.Since(pf.lastYahooAt) >= 5*time.Second {
				if yq, yErr := pf.yahoo.GetQuote(ctx, spec.Symbol, spec.Token); yErr == nil && yq != nil && yq.LTP > 0 {
					pf.lastYahooAt = time.Now()
					q = yq
					err = nil
					pf.log.Info().Str("symbol", spec.Symbol).Float64("ltp", q.LTP).Msg("price feed using yfinance fallback")
				}
			}
		}
		if err != nil {
			pf.log.Warn().Err(err).Str("symbol", spec.Symbol).Msg("price feed quote error")
			continue
		}
		if pf.store != nil {
			if err := pf.store.InsertPriceTick(ctx, spec.Symbol, q.LTP, 0, 0, 0); err != nil {
				pf.log.Warn().Err(err).Msg("insert price tick failed")
			}
		}
		ev := eventbus.NewPriceTickEvent(spec.Symbol, q.LTP, 0)
		if pf.bus != nil {
			if err := pf.bus.Publish(ctx, ev); err != nil {
				pf.log.Warn().Err(err).Msg("publish price tick event failed")
			}
		}
		if pf.pgBus != nil {
			if err := pf.pgBus.Publish(ctx, string(eventbus.EventPriceTick), ev.Payload); err != nil {
				pf.log.Warn().Err(err).Msg("publish price tick to postgres failed")
			}
		}
	}
}
