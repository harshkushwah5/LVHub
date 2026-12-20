package backfill

import (
	"context"
	"fmt"
	"time"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/clients"
)

// CandleRunner fetches historical OHLCV candles from Angel One in resumable batches.
type CandleRunner struct {
	angel      *clients.AngelClient
	store      BackfillStorer
	batchPause time.Duration
	log        zerolog.Logger
}

// NewCandleRunner constructs a CandleRunner.
func NewCandleRunner(angel *clients.AngelClient, store BackfillStorer, log zerolog.Logger) *CandleRunner {
	return &CandleRunner{angel: angel, store: store, batchPause: 500 * time.Millisecond, log: log}
}

// Run fetches historical candles in batches and checkpoints after each batch.
func (r *CandleRunner) Run(ctx context.Context, job Job) (int, int, time.Time, error) {
	if r.angel == nil {
		return 0, 0, time.Time{}, fmt.Errorf("angel client is nil")
	}
	token, ok := clients.AngelSymbolTokens[job.Symbol]
	if !ok {
		return 0, 0, time.Time{}, fmt.Errorf("unknown symbol: %s", job.Symbol)
	}

	start := job.PeriodStart
	if job.LastCheckpoint != nil && job.LastCheckpoint.After(start) {
		start = job.LastCheckpoint.AddDate(0, 0, 1)
	}
	end := job.PeriodEnd

	totalFetched := 0
	totalStored := 0
	lastCheckpoint := start

	batchSize := 30 * 24 * time.Hour
	if job.Timeframe == "ONE_DAY" {
		batchSize = 365 * 24 * time.Hour
	}

	for cursor := start; cursor.Before(end); cursor = cursor.Add(batchSize) {
		if ctx.Err() != nil {
			return totalFetched, totalStored, lastCheckpoint, ctx.Err()
		}
		batchEnd := cursor.Add(batchSize)
		if batchEnd.After(end) {
			batchEnd = end
		}

		candles, err := r.angel.GetHistoricalCandles(ctx, "NSE", job.Symbol, token, job.Timeframe, cursor, batchEnd)
		if err != nil {
			return totalFetched, totalStored, lastCheckpoint, fmt.Errorf("fetch %s %s: %w", cursor.Format("2006-01-02"), batchEnd.Format("2006-01-02"), err)
		}
		totalFetched += len(candles)

		n, err := r.store.BulkInsertHistoricalCandles(ctx, job.Symbol, job.Timeframe, candles)
		if err != nil {
			return totalFetched, totalStored, lastCheckpoint, fmt.Errorf("store: %w", err)
		}
		totalStored += n
		lastCheckpoint = batchEnd

		if err := r.store.UpdateJobProgress(ctx, job.ID, batchEnd, totalFetched, totalStored); err != nil {
			r.log.Warn().Err(err).Msg("update job progress failed")
		}
		if r.batchPause > 0 {
			time.Sleep(r.batchPause)
		}
	}

	return totalFetched, totalStored, lastCheckpoint, nil
}
