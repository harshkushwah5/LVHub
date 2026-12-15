package storage

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOptionsEnrichmentStorage(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping PostgreSQL options integration test")
	}

	ctx := context.Background()
	store, err := NewPostgresStore(ctx, dsn)
	require.NoError(t, err)
	defer store.Close()

	require.NoError(t, RunMigrations(dsn, "migrations"))

	expiry := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)

	// 1. Insert and query OptionsSignal
	sig := OptionsSignal{
		Symbol:     "NIFTY",
		Direction:  "CE",
		Confidence: 72.5,
		Strike:     24500,
		Expiry:     expiry,
		Premium:    140.0,
		LotSize:    75,
		StopLoss:   98.0,
		Reason:     "OIPCR=1.45, Buildup=long_buildup, Spot=24510",
		Context:    map[string]any{"spot": 24510, "pcr": 1.45},
	}
	sigID, err := store.InsertOptionsSignal(ctx, sig)
	require.NoError(t, err)
	assert.Positive(t, sigID)

	sigs, err := store.GetRecentOptionsSignals(ctx, "NIFTY", 5)
	require.NoError(t, err)
	require.NotEmpty(t, sigs)
	assert.Equal(t, sigID, sigs[0].ID)
	assert.Equal(t, "CE", sigs[0].Direction)
	assert.InDelta(t, 98.0, sigs[0].StopLoss, 0.01)

	gotSig, err := store.GetOptionsSignalByID(ctx, sigID)
	require.NoError(t, err)
	require.NotNil(t, gotSig)
	assert.Equal(t, "NIFTY", gotSig.Symbol)

	// 2. Insert, query open, and close OptionsTrade
	entryTime := time.Now().UTC().Add(-1 * time.Hour)
	trade := OptionsTrade{
		SignalID:     sigID,
		Symbol:       "NIFTY",
		Direction:    "CE",
		Strike:       24500,
		Expiry:       expiry,
		EntryPremium: 140.0,
		LotSize:      75,
		Lots:         1,
		EntryTime:    entryTime,
		Status:       "open",
	}
	tradeID, err := store.InsertOptionsTrade(ctx, trade)
	require.NoError(t, err)
	assert.Positive(t, tradeID)

	openTrades, err := store.GetOpenOptionsTrades(ctx, "NIFTY")
	require.NoError(t, err)
	foundOpen := false
	for _, tr := range openTrades {
		if tr.ID == tradeID {
			foundOpen = true
			break
		}
	}
	assert.True(t, foundOpen, "expected newly inserted trade in open trades")

	exitTime := time.Now().UTC()
	require.NoError(t, store.CloseOptionsTrade(ctx, tradeID, 180.0, 3000.0, exitTime))

	closedTrades, err := store.GetOptionsTrades(ctx, "NIFTY", time.Now().UTC().Add(-24*time.Hour))
	require.NoError(t, err)
	require.NotEmpty(t, closedTrades)

	// 3. Upsert and get OptionsPerformance
	periodStart := time.Now().UTC().AddDate(0, 0, -1)
	periodEnd := time.Now().UTC().Add(1 * time.Minute)
	require.NoError(t, store.UpsertOptionsPerformance(ctx, "NIFTY", periodStart, periodEnd))

	perf, err := store.GetOptionsPerformance(ctx, "NIFTY", time.Now().UTC().AddDate(0, 0, -7))
	require.NoError(t, err)
	require.NotNil(t, perf)
	assert.Equal(t, "NIFTY", perf.Symbol)
	assert.GreaterOrEqual(t, perf.TotalTrades, 1)
}
