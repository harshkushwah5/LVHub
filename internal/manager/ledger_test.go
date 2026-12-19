package manager

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/agents"
	"github.com/harshkushwah5/LVHub/internal/timeframe"
)

func TestBuildCycleRowsFreshOnlyWithSpots(t *testing.T) {
	cycle := time.Date(2026, 12, 21, 4, 30, 0, 0, time.UTC) // 10:00 IST
	mt := &agents.AgentReport{Agent: "market_trend", Data: map[string]interface{}{"nifty_ltp": 24000.0, "banknifty_ltp": 52000.0},
		Signals: []agents.Signal{{Direction: "bullish"}}, Confidence: 0.6}
	oc := &agents.AgentReport{Agent: "options_chain", Data: map[string]interface{}{"analyses": map[string]agents.OptionsAnalysis{
		"NIFTY":     {Spot: 24005, Direction: "bearish", Confidence: 0.4},
		"BANKNIFTY": {Spot: 52010, Direction: "neutral", Confidence: 0.1},
	}}}
	news := &agents.AgentReport{Agent: "news_sentiment", Reused: true, Signals: []agents.Signal{{Direction: "bullish"}}}
	mtf := &timeframe.MTFResult{Direction: "bullish", Confluence: 0.5}
	cons := ConsensusResult{ConsensusReached: true, Direction: "bullish", AvgConfidence: 0.55, AgreeCount: 2}

	rows := buildCycleRows(cycle, []*agents.AgentReport{mt, oc, news}, mtf, cons)
	// market_trend NIFTY, options_chain NIFTY + BANKNIFTY, mtf, consensus; the reused news report adds nothing.
	require.Len(t, rows, 5)
	byKey := map[string]float64{}
	for _, r := range rows {
		require.NotNil(t, r.Spot)
		byKey[r.Agent+"/"+r.Symbol] = *r.Spot
		assert.Equal(t, cycle, r.CycleAt)
		assert.Equal(t, "2026-12-20", r.AgentVersion)
	}
	assert.Equal(t, 24000.0, byKey["market_trend/NIFTY"], "NIFTY spot comes from market_trend first")
	assert.Equal(t, 52010.0, byKey["options_chain/BANKNIFTY"], "BANKNIFTY spot comes from options_chain first")
	assert.Equal(t, "neutral", rows[2].Direction, "neutral predictions are stored too")

	// No live spot in the cycle: rows are written with spot NULL.
	rows = buildCycleRows(cycle, []*agents.AgentReport{news}, mtf, ConsensusResult{})
	require.Len(t, rows, 1)
	assert.Nil(t, rows[0].Spot)
}
