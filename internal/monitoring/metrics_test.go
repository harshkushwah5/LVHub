package monitoring

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPrometheusMetricsOutput(t *testing.T) {
	ResearchCyclesTotal.Inc()
	SignalsGeneratedTotal.WithLabelValues("options_chain", "bullish").Inc()
	TradesSentTotal.Inc()
	DailyPnL.Set(1250.5)
	VixLevel.Set(14.2)

	txt, err := GatherText()
	require.NoError(t, err)
	assert.Contains(t, txt, "research_cycles_total")
	assert.Contains(t, txt, "signals_generated_total")
	assert.Contains(t, txt, "daily_pnl")
}
