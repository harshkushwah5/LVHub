package backfill

import (
	"context"
	"fmt"
	"time"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/clients"
)

// VIXRunner fetches daily India VIX candles via Angel One and stores them in historical_vix.
type VIXRunner struct {
	angel *clients.AngelClient
	store BackfillStorer
	log   zerolog.Logger
}

// NewVIXRunner constructs a VIXRunner.
func NewVIXRunner(angel *clients.AngelClient, store BackfillStorer, log zerolog.Logger) *VIXRunner {
	return &VIXRunner{angel: angel, store: store, log: log}
}

// Run fetches daily India VIX bars for [PeriodStart, PeriodEnd].
func (r *VIXRunner) Run(ctx context.Context, job Job) (int, int, time.Time, error) {
	if r.angel == nil {
		return 0, 0, time.Time{}, fmt.Errorf("angel client is nil")
	}
	token := clients.AngelSymbolTokens["INDIAVIX"]
	candles, err := r.angel.GetHistoricalCandles(ctx, "NSE", "India VIX", token, "ONE_DAY", job.PeriodStart, job.PeriodEnd)
	if err != nil {
		return 0, 0, job.PeriodStart, err
	}
	stored := 0
	for _, c := range candles {
		if err := r.store.InsertHistoricalVIX(ctx, c.Timestamp, c.Open, c.High, c.Low, c.Close); err == nil {
			stored++
		}
	}
	return len(candles), stored, job.PeriodEnd, nil
}
