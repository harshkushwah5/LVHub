package manager

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/agents"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

var updateGolden = flag.Bool("update-golden", false, "rewrite testdata/*.golden from the current code")

// checkGolden compares v, as indented JSON, with testdata/<name>.golden.
func checkGolden(t *testing.T, name string, v any) {
	t.Helper()
	got, err := json.MarshalIndent(v, "", "  ")
	require.NoError(t, err)
	got = append(got, '\n')
	path := filepath.Join("testdata", name+".golden")
	if *updateGolden {
		require.NoError(t, os.MkdirAll("testdata", 0o755))
		require.NoError(t, os.WriteFile(path, got, 0o644))
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err, "run go test -run %s -update-golden once to create it", t.Name())
	assert.Equal(t, strings.ReplaceAll(string(want), "\r\n", "\n"), string(got))
}

func goldenReport(agent, dir string, conf float64) *agents.AgentReport {
	return &agents.AgentReport{Agent: agent, Symbol: "NIFTY", Confidence: conf,
		Signals: []agents.Signal{{Type: "direction", Symbol: "NIFTY", Direction: dir, Strength: conf}}}
}

// The equal-weight consensus for fixed sets of agent reports.
func TestGoldenConsensus(t *testing.T) {
	sets := map[string][]*agents.AgentReport{
		"three_bullish_confident": {
			goldenReport("market_trend", "bullish", 0.7), goldenReport("news_sentiment", "bullish", 0.65),
			goldenReport("options_chain", "bullish", 0.6), goldenReport("strategy_tester", "neutral", 0.5),
		},
		"three_bearish_low_confidence": {
			goldenReport("market_trend", "bearish", 0.5), goldenReport("news_sentiment", "bearish", 0.55),
			goldenReport("options_chain", "bearish", 0.6),
		},
		"two_against_one": {
			goldenReport("market_trend", "bullish", 0.9), goldenReport("news_sentiment", "bullish", 0.9),
			goldenReport("options_chain", "bearish", 0.8),
		},
		"tie": {
			goldenReport("market_trend", "bullish", 0.8), goldenReport("options_chain", "bearish", 0.8),
		},
		"empty_and_nil": {nil, {Agent: "market_trend"}},
	}
	out := map[string]any{}
	for name, reps := range sets {
		res := EvaluateConsensus(reps)
		res.Timestamp = time.Time{}
		res.Reports = nil
		out[name] = res
	}
	checkGolden(t, "consensus_equal", out)

	weights := map[string]float64{"market_trend": 0.2, "news_sentiment": 0, "options_chain": 0.15, "mtf": 0.1}
	scored := map[string]any{
		"two_agree":     ScoreConsensus(map[string]string{"market_trend": "bullish", "options_chain": "bullish", "mtf": "neutral"}, weights),
		"one_disagrees": ScoreConsensus(map[string]string{"market_trend": "bullish", "options_chain": "bullish", "mtf": "bearish"}, weights),
		"zero_weight":   ScoreConsensus(map[string]string{"news_sentiment": "bearish"}, weights),
	}
	checkGolden(t, "consensus_scored", scored)
}

// The gate candidate (one lot) built for a consensus signal from fixed pricing inputs.
func TestGoldenConsensusCandidateSizing(t *testing.T) {
	out := map[string]any{
		"from_signal":       buildConsensusCandidate("bullish", 0.7, &storage.OptionsSignal{Premium: 86.41, StopLoss: 60.49, LotSize: 75}, 0, 0),
		"signal_bad_stop":   buildConsensusCandidate("bearish", 0.65, &storage.OptionsSignal{Premium: 90, StopLoss: 95, LotSize: 75}, 0, 0),
		"fallback_pricing":  buildConsensusCandidate("bullish", 0.6, nil, 120, 65),
		"nothing_available": buildConsensusCandidate("bearish", 0.6, nil, 0, 0),
	}
	checkGolden(t, "consensus_candidate", out)
}
