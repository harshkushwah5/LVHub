package scorecard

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

// goldenLedger makes n scored predictions for one agent: cycles every 30 minutes from 09:35 IST, 11 a
// day; the market moves up on even rows and down on odd rows; the first `hits` rows are right.
func goldenLedger(agent string, hits, n int) []storage.AgentPrediction {
	var out []storage.AgentPrediction
	start := time.Date(2026, 12, 21, 9, 35, 0, 0, ist)
	for i := 0; i < n; i++ {
		c := start.AddDate(0, 0, i/11).Add(time.Duration(i%11) * 30 * time.Minute)
		move := 0.2
		if i%2 == 1 {
			move = -0.2
		}
		dir := map[bool]string{true: "bullish", false: "bearish"}[move > 0]
		out30, outClose := OutCorrect, OutCorrect
		if i >= hits {
			out30, outClose = OutWrong, OutWrong
			dir = map[bool]string{true: "bearish", false: "bullish"}[move > 0]
		}
		if i%7 == 6 {
			out30 = OutFlat
		}
		conf := 0.4 + float64(i%5)*0.1
		spot, m30, mc := 24000.0, move, move*2
		o30, oc := out30, outClose
		out = append(out, storage.AgentPrediction{CycleAt: c, Agent: agent, AgentVersion: "2026-12-20", Symbol: "NIFTY",
			Direction: dir, Confidence: &conf, Spot: &spot, Move30mPct: &m30, Outcome30m: &o30, MoveClosePct: &mc, OutcomeClose: &oc})
	}
	return out
}

// The scorecard lines and verdicts for fixed ledgers.
func TestGoldenScorecardVerdicts(t *testing.T) {
	var rows []storage.AgentPrediction
	rows = append(rows, goldenLedger("market_trend", 170, 200)...) // clear skill at 30m
	rows = append(rows, goldenLedger("news_sentiment", 105, 200)...)
	rows = append(rows, goldenLedger("options_chain", 20, 30)...) // too few rows
	checkGolden(t, "scorecard_lines", Build(rows))
}
