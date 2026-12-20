package agents

import (
	"encoding/json"
	"flag"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/clients"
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

// goldenChain builds a NIFTY chain around spot 24000, strikes 23500-24500 every 50. putOI and callOI
// give each strike's open interest; premiums are intrinsic value plus a time value that decays away
// from the money, with a 1% bid-ask spread.
func goldenChain(putOI, callOI func(strike float64) int) []clients.OptionQuote {
	const spot = 24000.0
	var out []clients.OptionQuote
	for k := 23500.0; k <= 24500; k += 50 {
		tv := 120 * math.Exp(-math.Abs(k-spot)/300)
		for _, side := range []string{"CE", "PE"} {
			intrinsic := math.Max(spot-k, 0)
			oi := callOI(k)
			if side == "PE" {
				intrinsic = math.Max(k-spot, 0)
				oi = putOI(k)
			}
			ltp := math.Round((intrinsic+tv)*100) / 100
			out = append(out, clients.OptionQuote{
				Symbol: "NIFTY", Expiry: "22DEC2026", Strike: k, OptionType: side,
				OI: oi, Volume: oi / 10, IV: 13.5, LTP: ltp,
				Bid: math.Round(ltp*0.995*100) / 100, Ask: math.Round(ltp*1.005*100) / 100,
			})
		}
	}
	return out
}

// The option-chain agent's analysis and chosen strike for three fixed chains.
func TestGoldenOptionChainDecisions(t *testing.T) {
	ist := time.FixedZone("IST", 5*3600+30*60)
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, ist)
	expiry := time.Date(2026, 12, 22, 15, 30, 0, 0, ist)
	budget := RiskBudget{MaxRiskPerTrade: 2000, MaxPerPosition: 10000}
	wall := func(base, peak int, at float64) func(float64) int {
		return func(k float64) int {
			if k == at {
				return peak
			}
			return base
		}
	}
	cases := []struct {
		name, want    string
		putOI, callOI func(float64) int
	}{
		// Puts outweigh calls (PCR 1.5) and the put wall is close below spot: room to run up.
		{"bullish", "bullish", wall(150000, 900000, 23900), wall(100000, 600000, 24400)},
		// The mirror: calls outweigh puts and the call wall is close above spot.
		{"bearish", "bearish", wall(100000, 600000, 23600), wall(150000, 900000, 24100)},
		// Balanced OI, walls equally far away.
		{"neutral", "neutral", wall(120000, 500000, 23700), wall(120000, 500000, 24300)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			quotes := goldenChain(c.putOI, c.callOI)
			an := AnalyzeOptionsChain("NIFTY", 24000, expiry, now, quotes, nil, nil, nil)
			assert.Equal(t, c.want, an.Direction)
			sig := BuildOptionsSignal("NIFTY", 24000, expiry, quotes, an, 75, budget)
			checkGolden(t, "option_chain_"+c.name, map[string]any{"analysis": an, "signal": sig})
		})
	}
}
