package backfill

import (
	"context"
	"errors"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

type mockBackfillStore struct {
	mu       sync.Mutex
	nextID   int
	jobs     map[int]storage.BackfillJob
	optEOD   []storage.HistoricalOptionEOD
	spotPx   map[string]float64
	updated  map[int64]float64
}

func newMockBackfillStore() *mockBackfillStore {
	return &mockBackfillStore{
		nextID:  1,
		jobs:    make(map[int]storage.BackfillJob),
		spotPx:  make(map[string]float64),
		updated: make(map[int64]float64),
	}
}

func (m *mockBackfillStore) CreateBackfillJob(_ context.Context, jobType, symbol, timeframe string, from, to time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.nextID
	m.nextID++
	m.jobs[id] = storage.BackfillJob{
		ID: id, JobType: jobType, Symbol: symbol, Timeframe: timeframe,
		PeriodStart: from, PeriodEnd: to, Status: "pending",
	}
	return id, nil
}

func (m *mockBackfillStore) GetPendingBackfillJobs(_ context.Context) ([]storage.BackfillJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []storage.BackfillJob
	for _, j := range m.jobs {
		if j.Status == "pending" {
			out = append(out, j)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (m *mockBackfillStore) MarkJobRunning(_ context.Context, jobID int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	j := m.jobs[jobID]
	j.Status = "running"
	m.jobs[jobID] = j
	return nil
}

func (m *mockBackfillStore) UpdateJobProgress(_ context.Context, jobID int, checkpoint time.Time, fetched, stored int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	j := m.jobs[jobID]
	j.LastCheckpoint = &checkpoint
	j.RowsFetched = fetched
	j.RowsStored = stored
	m.jobs[jobID] = j
	return nil
}

func (m *mockBackfillStore) MarkJobCompleted(_ context.Context, jobID int, checkpoint time.Time, fetched, stored int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	j := m.jobs[jobID]
	j.Status = "completed"
	j.LastCheckpoint = &checkpoint
	j.RowsFetched = fetched
	j.RowsStored = stored
	m.jobs[jobID] = j
	return nil
}

func (m *mockBackfillStore) MarkJobFailed(_ context.Context, jobID int, errMsg string, checkpoint time.Time, fetched, stored int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	j := m.jobs[jobID]
	j.Status = "failed"
	j.ErrorMessage = errMsg
	j.LastCheckpoint = &checkpoint
	j.RowsFetched = fetched
	j.RowsStored = stored
	m.jobs[jobID] = j
	return nil
}

func (m *mockBackfillStore) BulkInsertHistoricalCandles(_ context.Context, _, _ string, candles []clients.Candle) (int, error) {
	return len(candles), nil
}

func (m *mockBackfillStore) BulkInsertHistoricalOptionEOD(_ context.Context, optRows []storage.HistoricalOptionEOD) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.optEOD = append(m.optEOD, optRows...)
	return len(optRows), nil
}

func (m *mockBackfillStore) GetOptionsNeedingIV(_ context.Context, _ int) ([]storage.HistoricalOptionEOD, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []storage.HistoricalOptionEOD
	for _, r := range m.optEOD {
		if r.ImpliedVol == nil {
			out = append(out, r)
		}
	}
	return out, nil
}

func (m *mockBackfillStore) UpdateOptionIV(_ context.Context, rowID int64, iv float64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.updated[rowID] = iv
	for i := range m.optEOD {
		if m.optEOD[i].ID == rowID {
			v := iv
			m.optEOD[i].ImpliedVol = &v
		}
	}
	return nil
}

func (m *mockBackfillStore) GetHistoricalSpotClose(_ context.Context, symbol string, _ time.Time) (float64, error) {
	return m.spotPx[symbol], nil
}

func (m *mockBackfillStore) InsertHistoricalVIX(_ context.Context, _ time.Time, _, _, _, _ float64) error {
	return nil
}

func (m *mockBackfillStore) InsertHistoricalSectorEOD(_ context.Context, _ time.Time, _ string, _ storage.SectorRec) error {
	return nil
}

type mockRunner struct {
	err       error
	seenStart time.Time
}

func (r *mockRunner) Run(_ context.Context, job Job) (int, int, time.Time, error) {
	if job.LastCheckpoint != nil && job.LastCheckpoint.After(job.PeriodStart) {
		r.seenStart = job.LastCheckpoint.AddDate(0, 0, 1)
	} else {
		r.seenStart = job.PeriodStart
	}
	if r.err != nil {
		return 5, 0, r.seenStart, r.err
	}
	return 10, 10, job.PeriodEnd, nil
}

func TestSchedulerEnqueueRunAndCheckpointResume(t *testing.T) {
	ctx := context.Background()
	st := newMockBackfillStore()
	runnerOK := &mockRunner{}
	runnerFail := &mockRunner{err: errors.New("upstream 503")}

	sched := NewSchedulerWithRunners(st, map[string]JobRunner{
		"candles":  runnerOK,
		"bhavcopy": runnerFail,
	}, zerolog.Nop())

	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	id1, err := sched.EnqueueJob(ctx, "candles", "NIFTY", "ONE_DAY", from, to)
	require.NoError(t, err)
	assert.Equal(t, "pending", st.jobs[id1].Status)

	// Set checkpoint on job 2 to verify resume starts from day after
	id2, err := sched.EnqueueJob(ctx, "candles", "BANKNIFTY", "ONE_DAY", from, to)
	require.NoError(t, err)
	cp := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	j2 := st.jobs[id2]
	j2.LastCheckpoint = &cp
	st.jobs[id2] = j2

	id3, err := sched.EnqueueJob(ctx, "bhavcopy", "", "DAILY_EOD", from, to)
	require.NoError(t, err)

	require.NoError(t, sched.RunPending(ctx))

	assert.Equal(t, "completed", st.jobs[id1].Status)
	assert.Equal(t, 10, st.jobs[id1].RowsStored)

	assert.Equal(t, "completed", st.jobs[id2].Status)
	assert.Equal(t, time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC), runnerOK.seenStart)

	assert.Equal(t, "failed", st.jobs[id3].Status)
	assert.Contains(t, st.jobs[id3].ErrorMessage, "upstream 503")
}
