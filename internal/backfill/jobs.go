package backfill

import (
	"context"
	"net/http"
	"time"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// Job aliases storage.BackfillJob for backfill runners.
type Job = storage.BackfillJob

// BackfillStorer abstracts storage methods used by backfill runners and scheduler.
type BackfillStorer interface {
	CreateBackfillJob(ctx context.Context, jobType, symbol, timeframe string, from, to time.Time) (int, error)
	GetPendingBackfillJobs(ctx context.Context) ([]storage.BackfillJob, error)
	MarkJobRunning(ctx context.Context, jobID int) error
	UpdateJobProgress(ctx context.Context, jobID int, checkpoint time.Time, fetched, stored int) error
	MarkJobCompleted(ctx context.Context, jobID int, checkpoint time.Time, fetched, stored int) error
	MarkJobFailed(ctx context.Context, jobID int, errMsg string, checkpoint time.Time, fetched, stored int) error
	BulkInsertHistoricalCandles(ctx context.Context, symbol, timeframe string, candles []clients.Candle) (int, error)
	BulkInsertHistoricalOptionEOD(ctx context.Context, optRows []storage.HistoricalOptionEOD) (int, error)
	GetOptionsNeedingIV(ctx context.Context, limit int) ([]storage.HistoricalOptionEOD, error)
	UpdateOptionIV(ctx context.Context, rowID int64, iv float64) error
	GetHistoricalSpotClose(ctx context.Context, symbol string, date time.Time) (float64, error)
	InsertHistoricalVIX(ctx context.Context, date time.Time, open, high, low, close float64) error
	InsertHistoricalSectorEOD(ctx context.Context, date time.Time, sectorName string, rec storage.SectorRec) error
}

// JobRunner executes a single backfill job with checkpointing.
type JobRunner interface {
	Run(ctx context.Context, job Job) (rowsFetched, rowsStored int, lastCheckpoint time.Time, err error)
}

// Scheduler enqueues and runs pending backfill jobs sequentially.
type Scheduler struct {
	store   BackfillStorer
	runners map[string]JobRunner
	log     zerolog.Logger
}

// NewScheduler constructs a Scheduler wired with all backfill runners.
func NewScheduler(store BackfillStorer, angel *clients.AngelClient, httpClient *http.Client, log zerolog.Logger) *Scheduler {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &Scheduler{
		store: store,
		log:   log,
		runners: map[string]JobRunner{
			"candles":  NewCandleRunner(angel, store, log),
			"bhavcopy": NewBhavcopyRunner(httpClient, store, log),
			"vix":      NewVIXRunner(angel, store, log),
			"sector":   NewSectorRunner(angel, store, log),
		},
	}
}

// NewSchedulerWithRunners constructs a Scheduler with custom runners (for testing).
func NewSchedulerWithRunners(store BackfillStorer, runners map[string]JobRunner, log zerolog.Logger) *Scheduler {
	return &Scheduler{store: store, runners: runners, log: log}
}

// EnqueueJob creates a pending backfill job in storage.
func (s *Scheduler) EnqueueJob(ctx context.Context, jobType, symbol, timeframe string, from, to time.Time) (int, error) {
	return s.store.CreateBackfillJob(ctx, jobType, symbol, timeframe, from, to)
}

// RunPending picks all pending jobs and runs them one by one, checkpointing progress.
func (s *Scheduler) RunPending(ctx context.Context) error {
	jobs, err := s.store.GetPendingBackfillJobs(ctx)
	if err != nil {
		return err
	}
	for _, j := range jobs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		runner, ok := s.runners[j.JobType]
		if !ok {
			s.log.Warn().Str("type", j.JobType).Msg("no runner for job type")
			continue
		}

		if err := s.store.MarkJobRunning(ctx, j.ID); err != nil {
			s.log.Warn().Err(err).Msg("mark job running failed")
		}
		fetched, stored, checkpoint, err := runner.Run(ctx, j)
		if err != nil {
			if err := s.store.MarkJobFailed(ctx, j.ID, err.Error(), checkpoint, fetched, stored); err != nil {
				s.log.Warn().Err(err).Msg("recording the job failure failed")
			}
			s.log.Error().Err(err).Int("job_id", j.ID).Msg("backfill job failed")
			continue
		}
		if err := s.store.MarkJobCompleted(ctx, j.ID, checkpoint, fetched, stored); err != nil {
			s.log.Warn().Err(err).Msg("mark job completed failed")
		}
		s.log.Info().Int("job_id", j.ID).Int("rows", stored).Msg("backfill job completed")
	}
	return nil
}
