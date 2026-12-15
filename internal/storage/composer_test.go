package storage

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStrategyComposerStorage(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping PostgreSQL composer storage test")
	}

	ctx := context.Background()
	store, err := NewPostgresStore(ctx, dsn)
	require.NoError(t, err)
	defer store.Close()

	require.NoError(t, RunMigrations(dsn, "migrations"))

	spec := []byte(`{"schema_version":1,"name":"test_db_strat","conditions":{"logic":"AND","rules":[{"indicator":"pcr_oi","operator":"gt","value":1.1}]},"action":{"direction":"bullish"},"risk":{"max_position_size_multiplier":1.0,"stop_loss_pct":30}}`)
	id, err := store.InsertGeneratedStrategy(ctx, "test_db_strat", "db round-trip test", spec, nil, "manual")
	require.NoError(t, err)
	assert.Positive(t, id)

	got, err := store.GetStrategyByID(ctx, id)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, "paper", got.Status)

	require.NoError(t, store.UpdateStrategyStatus(ctx, id, "retired", "test cleanup"))
	got2, err := store.GetStrategyByID(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "retired", got2.Status)
}
