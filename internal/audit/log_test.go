package audit

import (
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAuditLogRoundTripAndAppendOnly(t *testing.T) {
	ctx := context.Background()
	al := NewLogger(nil, zerolog.Nop())

	al.Record(ctx, "trade_sent", "system", "NIFTY", map[string]interface{}{"signal_id": 42, "direction": "CE"}, "ok")
	al.Record(ctx, "auth_failure", "api:10.0.0.1", "/api/reports", nil, "denied")

	entries, err := al.Query(ctx, "trade_sent", time.Now().UTC().Add(-1*time.Hour), 10)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "trade_sent", entries[0].Action)
	assert.Equal(t, "system", entries[0].Actor)
	assert.Equal(t, "NIFTY", entries[0].Target)

	// Append-only enforcement at app layer
	assert.ErrorIs(t, al.Update(ctx, entries[0].ID), ErrAppendOnly)
	assert.ErrorIs(t, al.Delete(ctx, entries[0].ID), ErrAppendOnly)
}
