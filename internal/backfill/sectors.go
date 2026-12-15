package backfill

import (
	"context"
	"fmt"
	"time"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

var defaultSectorTokens = map[string]string{
	"BANKNIFTY": "99926009",
	"NIFTY_IT":  "99926008",
}

// SectorRunner fetches daily sector index candles via Angel One into historical_sector_eod.
type SectorRunner struct {
	angel *clients.AngelClient
	store BackfillStorer
	log   zerolog.Logger
}

// NewSectorRunner constructs a SectorRunner.
func NewSectorRunner(angel *clients.AngelClient, store BackfillStorer, log zerolog.Logger) *SectorRunner {
	return &SectorRunner{angel: angel, store: store, log: log}
}

// Run fetches daily candles for configured sectors.
func (r *SectorRunner) Run(ctx context.Context, job Job) (int, int, time.Time, error) {
	if r.angel == nil {
		return 0, 0, time.Time{}, fmt.Errorf("angel client is nil")
	}
	fetched, stored := 0, 0
	for sec, tok := range defaultSectorTokens {
		candles, err := r.angel.GetHistoricalCandles(ctx, "NSE", sec, tok, "ONE_DAY", job.PeriodStart, job.PeriodEnd)
		if err != nil {
			r.log.Warn().Err(err).Str("sector", sec).Msg("sector backfill failed")
			continue
		}
		fetched += len(candles)
		var prevClose float64
		for _, c := range candles {
			var chgPct float64
			if prevClose > 0 {
				chgPct = ((c.Close - prevClose) / prevClose) * 100.0
			}
			prevClose = c.Close
			if err := r.store.InsertHistoricalSectorEOD(ctx, c.Timestamp, sec, storage.SectorRec{
				Open: c.Open, High: c.High, Low: c.Low, Close: c.Close, ChangePct: chgPct, Volume: c.Volume,
			}); err == nil {
				stored++
			}
		}
	}
	return fetched, stored, job.PeriodEnd, nil
}
