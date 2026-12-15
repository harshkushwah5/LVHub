package backfill

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

type mockLVTradeStore struct {
	mu      sync.Mutex
	candles map[string]storage.HistoricalCandle
	fiiDii  map[string]bool
	imports []string
}

func newMockLVTradeStore() *mockLVTradeStore {
	return &mockLVTradeStore{
		candles: make(map[string]storage.HistoricalCandle),
		fiiDii:  make(map[string]bool),
	}
}

func (m *mockLVTradeStore) BulkInsertHistoricalCandlesWithSource(_ context.Context, candles []storage.HistoricalCandle, _ string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	inserted := 0
	for _, c := range candles {
		k := fmt.Sprintf("%s|%s|%d", c.Symbol, c.Timeframe, c.BarTime.Unix())
		if _, exists := m.candles[k]; !exists {
			m.candles[k] = c
			inserted++
		}
	}
	return inserted, nil
}

func (m *mockLVTradeStore) BulkInsertHistoricalOptionEOD(_ context.Context, optRows []storage.HistoricalOptionEOD) (int, error) {
	return len(optRows), nil
}

func (m *mockLVTradeStore) UpsertFIIDII(_ context.Context, date time.Time, category string, _, _, _ float64, _ *time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := date.Format("2006-01-02") + "|" + category
	if m.fiiDii[k] {
		return false, nil
	}
	m.fiiDii[k] = true
	return true, nil
}

func (m *mockLVTradeStore) RecordLVTradeImport(_ context.Context, importType, _ string, _, _, _ int, _, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.imports = append(m.imports, importType)
	return nil
}

func TestLVTradeImportFixtureAndIdempotency(t *testing.T) {
	ctx := context.Background()
	st := newMockLVTradeStore()
	fixturePath := filepath.Join("testdata", "lvtrade_fixture")

	imp := NewLVTradeImporter(st, fixturePath, zerolog.Nop())
	res, err := imp.ImportAll(ctx)
	require.NoError(t, err)

	// 2 CSV files: TESTSYM (10 rows) + NIFTY 50 (5 rows) = 15 candles
	assert.Equal(t, 2, res.HistoryCandles.FilesScanned)
	assert.Equal(t, 15, res.HistoryCandles.RowsRead)
	assert.Equal(t, 15, res.HistoryCandles.RowsInserted)

	// Check "NIFTY 50.csv" -> "NIFTY 50" symbol mapping
	foundNifty50 := false
	for _, c := range st.candles {
		if c.Symbol == "NIFTY 50" {
			foundNifty50 = true
			break
		}
	}
	assert.True(t, foundNifty50, "expected NIFTY 50 symbol from filename")

	// FII/DII: 3 rows
	assert.Equal(t, 3, res.FIIDII.RowsRead)
	assert.Equal(t, 3, res.FIIDII.RowsInserted)

	// Idempotent second run: 0 new candles inserted
	res2, err := imp.ImportAll(ctx)
	require.NoError(t, err)
	assert.Equal(t, 0, res2.HistoryCandles.RowsInserted)
	assert.Equal(t, 15, res2.HistoryCandles.RowsSkipped)
}

func TestLVTradeImportMissingColumnAndFlexibleTime(t *testing.T) {
	tmp := t.TempDir()
	badCSV := filepath.Join(tmp, "bad.csv")
	require.NoError(t, os.WriteFile(badCSV, []byte("time,open,close\n2024-12-10 09:15:00+05:30,100,101\n"), 0644))

	imp := NewLVTradeImporter(newMockLVTradeStore(), tmp, zerolog.Nop())
	_, err := imp.importOneCSV(context.Background(), badCSV, "BAD", "FIVE_MINUTE")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "missing column")

	assert.False(t, parseFlexibleTime("2026-12-15T10:00:00Z").IsZero())
	assert.False(t, parseFlexibleTime(int64(1700000000)).IsZero())
	assert.False(t, parseFlexibleTime(int64(1700000000000)).IsZero())
}

func TestLVTradeImportShadowSQLite(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "shadow_paper.db")
	db, err := sql.Open("sqlite", dbPath)
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TABLE learning_candles (ts TEXT, symbol TEXT, open REAL, high REAL, low REAL, close REAL, volume REAL)`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO learning_candles VALUES ('2026-12-15 09:16:00+05:30', 'NIFTY', 24500, 24510, 24490, 24505, 100)`)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	st := newMockLVTradeStore()
	imp := NewLVTradeImporter(st, tmp, zerolog.Nop())
	stats := imp.importShadowLearningCandles(context.Background())
	assert.Equal(t, 1, stats.RowsRead)
	assert.Equal(t, 1, stats.RowsInserted)
}

func TestLVTradeImportIntegration(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	lvPath := os.Getenv("TEST_LVTRADE_PATH")
	if dsn == "" || lvPath == "" {
		t.Skip("TEST_DATABASE_URL or TEST_LVTRADE_PATH not set")
	}
	ctx := context.Background()
	store, err := storage.NewPostgresStore(ctx, dsn)
	require.NoError(t, err)
	defer store.Close()

	imp := NewLVTradeImporter(store, lvPath, zerolog.Nop())
	res, err := imp.ImportAll(ctx)
	require.NoError(t, err)
	assert.Greater(t, res.HistoryCandles.FilesScanned, 0)
}
