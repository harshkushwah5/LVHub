package storage

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPostgresInsertAndGetLatestReports(t *testing.T) {
	dbURL := os.Getenv("TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping PostgreSQL integration test")
	}

	ctx := context.Background()
	require.NoError(t, RunMigrations(dbURL, "migrations"))

	store, err := NewPostgresStore(ctx, dbURL)
	require.NoError(t, err)
	defer store.Close()

	id, err := store.InsertReport(ctx, "market_trend", "market_regime", "NIFTY", map[string]interface{}{"regime": "bullish"}, 0.85)
	require.NoError(t, err)
	assert.Greater(t, id, int64(0))

	reps, err := store.GetLatestReports(ctx, 5)
	require.NoError(t, err)
	require.NotEmpty(t, reps)
	assert.Equal(t, "market_trend", reps[0].AgentName)
}
