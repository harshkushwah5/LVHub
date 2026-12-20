package gate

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

	"github.com/harshkushwah5/LVHub/internal/config"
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

// The gate's decision for fixed candidates under fixed limits.
func TestGoldenGateDecisions(t *testing.T) {
	g := NewReleaseGate(config.RiskConfig{MaxPerPosition: 6500, MaxPositions: 3, MaxRiskPerTrade: 750, DailyLossLimit: 2000}, true)
	ist := time.FixedZone("IST", 5*3600+30*60)
	open := time.Date(2026, 12, 21, 10, 0, 0, 0, ist)
	closed := time.Date(2026, 12, 21, 16, 0, 0, 0, ist)
	lot := func(entry, stop float64, qty int) SignalCandidate {
		return SignalCandidate{Symbol: "NIFTY", Direction: "bullish", Strategy: "consensus", EntryPrice: entry, StopLoss: stop,
			Target: entry * 1.4, Qty: qty, PositionSize: entry * float64(qty), Confidence: 0.7, LotSize: qty}
	}
	cases := []struct {
		name      string
		at        time.Time
		cand      SignalCandidate
		dailyLoss float64
		active    int
	}{
		{"approved", open, lot(80, 72, 75), 0, 0},
		{"outside_market_hours", closed, lot(80, 72, 75), 0, 0},
		{"daily_loss_hit", open, lot(80, 72, 75), 2000, 0},
		{"max_positions", open, lot(80, 72, 75), 0, 3},
		{"one_lot_over_position_cap", open, lot(90, 82, 75), 0, 0},
		{"three_lots_reduced_to_two", open, SignalCandidate{Symbol: "NIFTY", Direction: "bearish", EntryPrice: 40, StopLoss: 35, Qty: 225, PositionSize: 6000 * 1.5, LotSize: 75}, 0, 0},
		{"risk_over_limit", open, lot(60, 40, 75), 0, 0},
	}
	out := map[string]GateDecision{}
	for _, c := range cases {
		at := c.at
		g.nowFn = func() time.Time { return at }
		out[c.name] = g.Evaluate(c.cand, c.dailyLoss, c.active)
	}
	checkGolden(t, "gate_decisions", out)
}
