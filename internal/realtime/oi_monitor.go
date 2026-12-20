package realtime

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/eventbus"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// OIMonitor checks options chain OI changes every 5m and emits alerts above threshold (default 15%).
type OIMonitor struct {
	angel     *clients.AngelClient
	bus       *eventbus.EventBus
	store     *storage.Store
	symbols   []string
	threshold float64
	interval  time.Duration
	log       zerolog.Logger
}

// NewOIMonitor constructs an OIMonitor.
func NewOIMonitor(
	angel *clients.AngelClient,
	bus *eventbus.EventBus,
	store *storage.Store,
	symbols []string,
	threshold float64,
	interval time.Duration,
	log zerolog.Logger,
) *OIMonitor {
	if threshold <= 0 {
		threshold = 0.15
	}
	if interval <= 0 {
		interval = 5 * time.Minute
	}
	if len(symbols) == 0 {
		symbols = []string{"NIFTY", "BANKNIFTY"}
	}
	return &OIMonitor{
		angel:     angel,
		bus:       bus,
		store:     store,
		symbols:   symbols,
		threshold: threshold,
		interval:  interval,
		log:       log,
	}
}

// Start runs the OI monitoring loop until ctx is cancelled.
func (m *OIMonitor) Start(ctx context.Context) {
	ticker := time.NewTicker(m.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.CheckOnce(ctx, nil)
		}
	}
}

// CheckOnce compares current quotes against previous DB snapshot and publishes EventOIChange / EventRiskAlert.
func (m *OIMonitor) CheckOnce(ctx context.Context, currentBySymbol map[string][]clients.OptionQuote) {
	for _, sym := range m.symbols {
		var quotes []clients.OptionQuote
		if currentBySymbol != nil {
			quotes = currentBySymbol[sym]
		}
		if len(quotes) == 0 {
			continue
		}
		var prevRows []storage.OptionsSnapshotRow
		if m.store != nil {
			var prevRowsErr error
			prevRows, prevRowsErr = m.store.GetLatestOptionsSnapshot(ctx, sym)
			if prevRowsErr != nil {
				m.log.Warn().Err(prevRowsErr).Msg("get latest options snapshot failed")
			}
		}
		prevMap := make(map[string]int)
		for _, p := range prevRows {
			prevMap[fmt.Sprintf("%.0f:%s", p.Strike, p.OptionType)] = p.OI
		}
		for _, q := range quotes {
			oldOI := prevMap[fmt.Sprintf("%.0f:%s", q.Strike, q.OptionType)]
			if oldOI <= 0 {
				continue
			}
			chgPct := ((float64(q.OI) - float64(oldOI)) / float64(oldOI)) * 100.0
			if math.Abs(chgPct) > m.threshold*100.0 {
				if m.store != nil {
					if err := m.store.InsertOIChange(ctx, sym, q.Strike, q.OptionType, oldOI, q.OI, chgPct); err != nil {
						m.log.Warn().Err(err).Msg("insert oi change failed")
					}
				}
				if m.bus != nil {
					if err := m.bus.Publish(ctx, eventbus.NewOIChangeEvent(sym, q.Strike, q.OptionType, chgPct)); err != nil {
						m.log.Warn().Err(err).Msg("publish oi change event failed")
					}
					if math.Abs(chgPct) > 50.0 {
						if err := m.bus.Publish(ctx, eventbus.NewRiskAlertEvent(fmt.Sprintf("%s %.0f%s extreme OI shift %.1f%%", sym, q.Strike, q.OptionType, chgPct), "high")); err != nil {
							m.log.Warn().Err(err).Msg("publish risk alert event failed")
						}
					}
				}
			}
		}
	}
}
