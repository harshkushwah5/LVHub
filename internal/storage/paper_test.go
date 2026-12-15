package storage

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPaperPositionsStorage(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping PostgreSQL paper positions test")
	}

	ctx := context.Background()
	store, err := NewPostgresStore(ctx, dsn)
	require.NoError(t, err)
	defer store.Close()

	require.NoError(t, RunMigrations(dsn, "migrations"))

	expiry := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	pos1 := PaperPosition{
		Symbol:       "NIFTY",
		OptionType:   "CE",
		Strike:       24500,
		Expiry:       expiry,
		EntryPremium: 120,
		LotSize:      75,
		Lots:         1,
		StopLoss:     84,
		Target:       192,
		Status:       "open",
		OpenedAt:     time.Now().UTC(),
		Metadata:     map[string]interface{}{"confidence": 75},
	}
	id1, err := store.OpenPaperPosition(ctx, pos1)
	require.NoError(t, err)
	assert.Positive(t, id1)

	pos2 := pos1
	pos2.Symbol = "BANKNIFTY"
	pos2.OptionType = "PE"
	id2, err := store.OpenPaperPosition(ctx, pos2)
	require.NoError(t, err)
	assert.Positive(t, id2)

	got, err := store.GetPaperPosition(ctx, id1)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, "NIFTY", got.Symbol)

	openList, err := store.GetOpenPaperPositions(ctx)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(openList), 2)

	t1 := time.Now().UTC().Add(-2 * time.Minute)
	t2 := time.Now().UTC().Add(-1 * time.Minute)
	require.NoError(t, store.RecordPaperTick(ctx, PaperPositionTick{PositionID: id1, Premium: 130, UnderlyingSpot: 24520, IV: 14.1, PnL: 750, TickAt: t1}))
	require.NoError(t, store.RecordPaperTick(ctx, PaperPositionTick{PositionID: id1, Premium: 145, UnderlyingSpot: 24560, IV: 14.3, PnL: 1875, TickAt: t2}))

	ticks, err := store.GetPaperPositionTicks(ctx, id1, 10)
	require.NoError(t, err)
	require.Len(t, ticks, 2)
	assert.InDelta(t, 145.0, ticks[0].Premium, 0.01) // DESC order

	require.NoError(t, store.ClosePaperPosition(ctx, id1, 192.0, 5400.0, "closed_target", "target hit", time.Now().UTC()))
	closed, err := store.GetPaperPosition(ctx, id1)
	require.NoError(t, err)
	assert.Equal(t, "closed_target", closed.Status)
	assert.InDelta(t, 5400.0, closed.RealizedPnL, 0.01)
}
