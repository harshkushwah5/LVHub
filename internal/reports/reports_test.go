package reports

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDailyWeeklyReportsAndCSVExport(t *testing.T) {
	ctx := context.Background()
	dg := NewDailyGenerator(nil, nil, "", zerolog.Nop())
	sum, err := dg.Generate(ctx, time.Now().UTC())
	require.NoError(t, err)
	assert.Equal(t, 0, sum["total_trades"])

	wg := NewWeeklyGenerator(nil, nil, "", zerolog.Nop())
	wsum, err := wg.Generate(ctx)
	require.NoError(t, err)
	assert.Contains(t, wsum, "weekly_pnl")

	var buf bytes.Buffer
	require.NoError(t, ExportTrades(ctx, nil, time.Time{}, time.Time{}, &buf))
	assert.Contains(t, buf.String(), "strategy_name")

	var buf2 bytes.Buffer
	require.NoError(t, ExportSignals(ctx, nil, time.Time{}, time.Time{}, &buf2))
	assert.Contains(t, buf2.String(), "agent_name")
}
