package manager

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/agents"
	"github.com/harshkushwah5/LVHub/internal/scorecard"
	"github.com/harshkushwah5/LVHub/internal/timeframe"
)

func skillLine(agent, version string, low float64) scorecard.Line {
	return scorecard.Line{Agent: agent, AgentVersion: version, Symbol: "NIFTY", Horizon: scorecard.Horizon30m,
		WilsonLow: low, Verdict: scorecard.VerdictSkill}
}

func TestWeightsOnlyForSkillOnCurrentVersion(t *testing.T) {
	w := WeightsFromScorecard([]scorecard.Line{
		skillLine("market_trend", agents.MarketTrendVersion, 0.58),
		skillLine("news_sentiment", "2026-01-01", 0.70), // an older version never counts
		{Agent: "options_chain", AgentVersion: agents.OptionsChainVersion, Symbol: "NIFTY", Horizon: scorecard.Horizon30m,
			WilsonLow: 0.62, Verdict: scorecard.VerdictNoEvidence},
		{Agent: "mtf", AgentVersion: timeframe.MTFVersion, Symbol: "NIFTY", Horizon: scorecard.HorizonClose,
			WilsonLow: 0.65, Verdict: scorecard.VerdictSkill}, // the close horizon is not used
		skillLine("consensus", ConsensusVersion, 0.9), // not a scored agent
	})
	assert.InDelta(t, 0.08, w["market_trend"], 1e-9) // 0.58 - 0.50
	assert.Equal(t, 0.0, w["news_sentiment"])
	assert.Equal(t, 0.0, w["options_chain"])
	assert.Equal(t, 0.0, w["mtf"])
	_, ok := w["consensus"]
	assert.False(t, ok)
	assert.Len(t, w, 4)
}

func TestScoreConsensusAllZeroWeightsNeverReached(t *testing.T) {
	d := ScoreConsensus(map[string]string{"market_trend": "bullish", "news_sentiment": "bullish", "options_chain": "bullish", "mtf": "bullish"},
		WeightsFromScorecard(nil))
	assert.False(t, d.Reached)
	assert.Equal(t, "neutral", d.Direction)
	assert.Equal(t, 0.0, d.Score)
}

func TestScoreConsensusRule(t *testing.T) {
	w := map[string]float64{"market_trend": 0.08, "news_sentiment": 0.05, "options_chain": 0.0, "mtf": 0.02}

	// S = 0.08 + 0.05 + 0.02 = 0.15 > 0: bullish, three positive-weight agents agree. The zero-weight
	// options_chain disagreeing does not block it.
	d := ScoreConsensus(map[string]string{"market_trend": "bullish", "news_sentiment": "bullish", "options_chain": "bearish", "mtf": "bullish"}, w)
	assert.InDelta(t, 0.15, d.Score, 1e-9)
	assert.Equal(t, "bullish", d.Direction)
	assert.True(t, d.Reached)
	assert.Equal(t, 3, d.Agree)

	// S = 0.08 + 0.05 - 0.02 = 0.11: bullish, but a positive-weight agent (mtf) disagrees -> not reached.
	d = ScoreConsensus(map[string]string{"market_trend": "bullish", "news_sentiment": "bullish", "mtf": "bearish"}, w)
	assert.Equal(t, "bullish", d.Direction)
	assert.False(t, d.Reached)
	assert.Equal(t, 1, d.Disagree)

	// Only one positive-weight agent agrees (others neutral): S = -0.08, bearish, not reached.
	d = ScoreConsensus(map[string]string{"market_trend": "bearish", "news_sentiment": "neutral", "mtf": "neutral"}, w)
	assert.Equal(t, "bearish", d.Direction)
	assert.False(t, d.Reached)

	// Two agree bearish: S = -0.13, reached.
	d = ScoreConsensus(map[string]string{"market_trend": "bearish", "news_sentiment": "bearish", "mtf": "neutral"}, w)
	assert.Equal(t, "bearish", d.Direction)
	assert.True(t, d.Reached)
}

func TestCycleDirectionsAndShadowRow(t *testing.T) {
	cycle := time.Date(2026, 12, 21, 4, 30, 0, 0, time.UTC)
	mt := &agents.AgentReport{Agent: "market_trend", Data: map[string]interface{}{"nifty_ltp": 24000.0}, Signals: []agents.Signal{{Direction: "bullish"}}}
	news := &agents.AgentReport{Agent: "news_sentiment", Reused: true, Signals: []agents.Signal{{Direction: "bullish"}}}
	oc := &agents.AgentReport{Agent: "options_chain", Signals: []agents.Signal{{Direction: "bearish"}}, Data: map[string]interface{}{
		"analyses": map[string]agents.OptionsAnalysis{"NIFTY": {Direction: "neutral"}, "BANKNIFTY": {Direction: "bearish"}}}}
	tester := &agents.AgentReport{Agent: "strategy_tester", Signals: []agents.Signal{{Direction: "bullish"}}}
	dirs := cycleDirections([]*agents.AgentReport{mt, news, oc, tester}, &timeframe.MTFResult{Direction: "bullish"})
	assert.Equal(t, map[string]string{"market_trend": "bullish", "news_sentiment": "bullish", "options_chain": "neutral", "mtf": "bullish"}, dirs)

	d := ScoreConsensus(dirs, map[string]float64{"market_trend": 0.08, "news_sentiment": 0.05})
	require.True(t, d.Reached)
	row := scoredRow(cycle, d, []*agents.AgentReport{mt, news, oc})
	assert.Equal(t, "consensus_scored", row.Agent)
	assert.Equal(t, "bullish", row.Direction)
	require.NotNil(t, row.Spot)
	assert.Equal(t, 24000.0, *row.Spot)

	// Equal mode is untouched by the scored decision; scored mode replaces it.
	base := ConsensusResult{Direction: "bearish", ConsensusReached: false, AgreeCount: 1}
	live := d.asConsensus(base)
	assert.True(t, live.ConsensusReached)
	assert.Equal(t, "bullish", live.Direction)
	assert.Equal(t, "bearish", base.Direction)
}
