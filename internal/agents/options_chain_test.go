package agents

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

func TestBuildOptionsSignalWaitWhenLowConfidence(t *testing.T) {
	expiry := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	quotes := []clients.OptionQuote{
		{Symbol: "NIFTY", Strike: 24500, OptionType: "CE", LTP: 120.0, Bid: 119.0, Ask: 121.0, OI: 100000},
		{Symbol: "NIFTY", Strike: 24500, OptionType: "PE", LTP: 115.0, Bid: 114.0, Ask: 116.0, OI: 100000},
	}
	an := OptionsAnalysis{
		Symbol:     "NIFTY",
		Spot:       24510,
		OIPCR:      1.02,
		Buildup:    "neutral",
		MaxPain:    24500,
		ATMIV:      13.5,
		Direction:  "neutral",
		Confidence: 0.25, // < 0.30 -> WAIT
	}

	sig := BuildOptionsSignal("NIFTY", 24510, expiry, quotes, an, 65, RiskBudget{})
	assert.Equal(t, "WAIT", sig.Direction)
	assert.InDelta(t, 25.0, sig.Confidence, 0.01)
	// Lot size now comes from the scrip master (NIFTY = 65), was 75.
	assert.Equal(t, 65, sig.LotSize)
	assert.NotEmpty(t, sig.Reason)
}

func TestBuildOptionsSignalCEAndPESelection(t *testing.T) {
	expiry := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	// OI/Volume added so these contracts pass the liquidity checks (OI >= 10,000, volume >= 1,000).
	quotes := []clients.OptionQuote{
		{Symbol: "NIFTY", Strike: 24400, OptionType: "CE", LTP: 210.0, Bid: 208.0, Ask: 212.0, OI: 50000, Volume: 5000},
		{Symbol: "NIFTY", Strike: 24500, OptionType: "CE", LTP: 140.0, Bid: 139.0, Ask: 141.0, OI: 50000, Volume: 5000},
		{Symbol: "NIFTY", Strike: 24600, OptionType: "CE", LTP: 85.0, Bid: 84.0, Ask: 86.0, OI: 50000, Volume: 5000},
		{Symbol: "NIFTY", Strike: 24500, OptionType: "PE", LTP: 130.0, Bid: 129.0, Ask: 131.0, OI: 50000, Volume: 5000},
		{Symbol: "NIFTY", Strike: 24400, OptionType: "PE", LTP: 75.0, Bid: 74.0, Ask: 76.0, OI: 50000, Volume: 5000},
	}

	t.Run("bullish selects CE ATM/ATM+1 with 0.7 stop loss", func(t *testing.T) {
		an := OptionsAnalysis{
			Symbol:     "NIFTY",
			Spot:       24510,
			OIPCR:      1.45,
			Buildup:    "put_writing", // was long_buildup; buildup is now OI flow by side
			OIFlow:     0.8,
			MaxPain:    24600,
			ATMIV:      14.2,
			Score:      0.72,
			Direction:  "bullish",
			Confidence: 0.72,
		}
		// No budget: only liquidity checks apply, so ATM (24500, ask 141) is taken.
		sig := BuildOptionsSignal("NIFTY", 24510, expiry, quotes, an, 65, RiskBudget{})
		assert.Equal(t, "CE", sig.Direction)
		assert.InDelta(t, 72.0, sig.Confidence, 0.01)
		assert.Equal(t, 65, sig.LotSize)
		assert.True(t, sig.Strike == 24500 || sig.Strike == 24600, "expected ATM or ATM+1 CE strike, got %.0f", sig.Strike)
		assert.InDelta(t, 141.0, sig.Premium, 0.001, "entry is the ask")
		assert.InDelta(t, sig.Premium*0.7, sig.StopLoss, 0.01)
		// put_writing = 0.30*0.8 = 0.24, PCR_oversold = 0.25
		assert.Contains(t, sig.Reason, "put_writing")
		assert.Contains(t, sig.Reason, "PCR_oversold")
	})

	t.Run("bearish selects PE ATM/ATM-1 with 0.7 stop loss", func(t *testing.T) {
		an := OptionsAnalysis{
			Symbol:     "BANKNIFTY",
			Spot:       24490,
			OIPCR:      0.68,
			Buildup:    "call_writing",
			OIFlow:     -0.7,
			MaxPain:    24400,
			ATMIV:      16.0,
			Score:      -0.65,
			Direction:  "bearish",
			Confidence: 0.65,
		}
		sig := BuildOptionsSignal("BANKNIFTY", 24490, expiry, quotes, an, 30, RiskBudget{})
		assert.Equal(t, "PE", sig.Direction)
		assert.InDelta(t, 65.0, sig.Confidence, 0.01)
		// BANKNIFTY lot is 30 per the scrip master (was 15).
		assert.Equal(t, 30, sig.LotSize)
		assert.True(t, sig.Strike == 24500 || sig.Strike == 24400, "expected ATM or ATM-1 PE strike, got %.0f", sig.Strike)
		assert.Positive(t, sig.Premium)
		assert.InDelta(t, sig.Premium*0.7, sig.StopLoss, 0.01)
		assert.Contains(t, sig.Reason, "call_writing")
	})
}

func TestBuildOptionsSnapshotAndSpreadPct(t *testing.T) {
	exp := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	oq := clients.OptionQuote{
		Symbol:     "NIFTY",
		Token:      "12345",
		Strike:     24500,
		OptionType: "CE",
		LTP:        100.0,
		Bid:        98.0,
		Ask:        102.0,
		OI:         250000,
		Volume:     12000,
		IV:         14.5,
	}

	snap := BuildOptionsSnapshot("NIFTY", exp, oq, 65)
	require.Equal(t, "NIFTY", snap.Symbol)
	assert.Equal(t, "12345", snap.Token)
	assert.Equal(t, 65, snap.LotSize)
	assert.InDelta(t, 98.0, snap.Bid, 0.001)
	assert.InDelta(t, 102.0, snap.Ask, 0.001)
	// spread = (102 - 98) / 100 * 100 = 4.0%
	assert.InDelta(t, 4.0, snap.SpreadPct, 0.001)
	assert.InDelta(t, 0.0, ComputeSpreadPct(100, 0), 0.001)
}

// ---------- helpers for the scoring tests ----------

var (
	testNow    = time.Date(2026, 12, 21, 4, 30, 0, 0, time.UTC) // Monday 10:00 IST
	testExpFar = time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)  // 8 days out
	testExpTom = time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)  // 1 day out
)

const testSpot = 24500.0

// chain builds CE and PE quotes at spot+offset from two OI maps keyed by offset.
func chain(ceOI, peOI map[float64]int) []clients.OptionQuote {
	var out []clients.OptionQuote
	for off, oi := range ceOI {
		out = append(out, clients.OptionQuote{Symbol: "NIFTY", Strike: testSpot + off, OptionType: "CE", OI: oi, IV: 14, LTP: 100})
	}
	for off, oi := range peOI {
		out = append(out, clients.OptionQuote{Symbol: "NIFTY", Strike: testSpot + off, OptionType: "PE", OI: oi, IV: 14, LTP: 100})
	}
	return out
}

// reflect maps each contract (strike s, type, OI) to (2*spot - s, other type, same OI).
func reflect(qs []clients.OptionQuote) []clients.OptionQuote {
	out := make([]clients.OptionQuote, len(qs))
	for i, q := range qs {
		r := q
		r.Strike = 2*testSpot - q.Strike
		if q.OptionType == "CE" {
			r.OptionType = "PE"
		} else {
			r.OptionType = "CE"
		}
		out[i] = r
	}
	return out
}

func snapshot(qs []clients.OptionQuote, expiry, captured time.Time) []storage.OptionsSnapshotRow {
	out := make([]storage.OptionsSnapshotRow, len(qs))
	for i, q := range qs {
		out[i] = storage.OptionsSnapshotRow{Symbol: q.Symbol, Expiry: expiry, Strike: q.Strike, OptionType: q.OptionType,
			OI: q.OI, LTP: q.LTP, CapturedAt: captured}
	}
	return out
}

func withOI(qs []clients.OptionQuote, typ string, strike float64, delta int) []clients.OptionQuote {
	out := append([]clients.OptionQuote(nil), qs...)
	for i := range out {
		if out[i].OptionType == typ && out[i].Strike == strike {
			out[i].OI += delta
		}
	}
	return out
}

// asymChain: call wall +200, put wall -100, PCR 435k/290k = 1.5.
func asymChain() []clients.OptionQuote {
	return chain(
		map[float64]int{-200: 10000, -100: 20000, 0: 50000, 100: 60000, 200: 150000},
		map[float64]int{-200: 80000, -100: 200000, 0: 90000, 100: 40000, 200: 25000},
	)
}

// a. A chain mirrored around spot has no directional content.
func TestOptionsScoreMirroredChainIsNeutral(t *testing.T) {
	cases := []struct {
		name   string
		expiry time.Time
	}{
		{"far expiry", testExpFar},
		{"expiry tomorrow (max pain active)", testExpTom},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ce := map[float64]int{-200: 20000, -100: 40000, 0: 60000, 100: 80000, 200: 120000}
			pe := map[float64]int{}
			for off, oi := range ce {
				pe[-off] = oi
			}
			qs := chain(ce, pe)
			an := AnalyzeOptionsChain("NIFTY", testSpot, tc.expiry, testNow, qs, nil, nil, nil)
			assert.InDelta(t, 1.0, an.OIPCR, 1e-9)
			assert.InDelta(t, 0.0, an.WallSkew, 1e-9) // walls 24300 / 24700: room 200 each side
			assert.Equal(t, testSpot, an.MaxPain)
			assert.Equal(t, 0.0, an.Score)
			assert.Equal(t, "neutral", an.Direction)
			sig := BuildOptionsSignal("NIFTY", testSpot, tc.expiry, qs, an, 65, RiskBudget{})
			assert.Equal(t, "WAIT", sig.Direction)
		})
	}
}

// b. Reflecting the chain around spot (and swapping CE/PE) flips the score exactly.
func TestOptionsScoreFlipsUnderReflection(t *testing.T) {
	cur := asymChain()
	prevA := withOI(cur, "PE", testSpot-100, -20000) // 20k puts written since the previous snapshot
	captured := testNow.Add(-5 * time.Minute)
	cases := []struct {
		name   string
		expiry time.Time
		prev   bool
	}{
		{"walls + PCR", testExpFar, false},
		{"walls + PCR + OI flow", testExpFar, true},
		{"walls + PCR + OI flow + max pain", testExpTom, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var pa, pb []storage.OptionsSnapshotRow
			if tc.prev {
				pa = snapshot(prevA, tc.expiry, captured)
				pb = snapshot(reflect(prevA), tc.expiry, captured)
			}
			a := AnalyzeOptionsChain("NIFTY", testSpot, tc.expiry, testNow, cur, pa, nil, nil)
			b := AnalyzeOptionsChain("NIFTY", testSpot, tc.expiry, testNow, reflect(cur), pb, nil, nil)
			require.NotZero(t, a.Score)
			assert.Equal(t, -a.Score, b.Score)
			assert.Equal(t, a.Confidence, b.Confidence)
		})
	}
	// Arithmetic for the plain case: roomUp 200, roomDown 100 -> skew 1/3 -> +0.15*0.333 = +0.05;
	// PCR 1.5 > 1.2 -> +0.25; total 0.30. The reflection has skew -1/3 and PCR 0.667 < 0.7 -> -0.30.
	a := AnalyzeOptionsChain("NIFTY", testSpot, testExpFar, testNow, cur, nil, nil, nil)
	assert.InDelta(t, 0.30, a.Score, 1e-9)
}

// d. Buildup is OI flow by side; premiums do not matter; stale snapshots are ignored.
func TestOptionsOIFlow(t *testing.T) {
	base := asymChain()
	halved := append([]clients.OptionQuote(nil), base...)
	for i := range halved {
		halved[i].LTP /= 2
	}
	fresh := testNow.Add(-5 * time.Minute)
	// 00:05 IST on Dec 21; previous snapshot 10 minutes earlier is 23:55 IST on Dec 20.
	midnightNow := time.Date(2026, 12, 20, 18, 35, 0, 0, time.UTC)
	cases := []struct {
		name     string
		cur      []clients.OptionQuote
		prev     []clients.OptionQuote
		captured time.Time
		now      time.Time
		wantSign int
		label    string
	}{
		{"puts added", withOI(base, "PE", testSpot-100, 30000), base, fresh, testNow, 1, "put_writing"},
		{"calls added", withOI(base, "CE", testSpot+200, 30000), base, fresh, testNow, -1, "call_writing"},
		{"premiums halved, OI unchanged", halved, base, fresh, testNow, 0, "neutral"},
		{"previous snapshot 30 min old", withOI(base, "PE", testSpot-100, 30000), base, testNow.Add(-30 * time.Minute), testNow, 0, "neutral"},
		{"previous snapshot from yesterday", withOI(base, "PE", testSpot-100, 30000), base, midnightNow.Add(-10 * time.Minute), midnightNow, 0, "neutral"},
		{"change below 1% of total OI", withOI(base, "PE", testSpot-100, 5000), base, fresh, testNow, 0, "neutral"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prev := snapshot(tc.prev, testExpFar, tc.captured)
			an := AnalyzeOptionsChain("NIFTY", testSpot, testExpFar, tc.now, tc.cur, prev, nil, nil)
			switch tc.wantSign {
			case 1:
				assert.Greater(t, an.OIFlow, 0.0)
			case -1:
				assert.Less(t, an.OIFlow, 0.0)
			default:
				assert.Equal(t, 0.0, an.OIFlow)
			}
			assert.Equal(t, tc.label, an.Buildup)
		})
	}
	// Puts added only: dPut = +30,000, dCall = 0 -> flow = 1.0 -> +0.30 on top of the 0.30 base score.
	an := AnalyzeOptionsChain("NIFTY", testSpot, testExpFar, testNow, withOI(base, "PE", testSpot-100, 30000), snapshot(base, testExpFar, fresh), nil, nil)
	assert.InDelta(t, 1.0, an.OIFlow, 1e-9)
}

// e. Rich IV halves confidence and leaves score and direction alone.
func TestOptionsIVRichHalvesConfidence(t *testing.T) {
	qs := asymChain()                                       // ATM IV = 14
	normal := []float64{10, 12, 13, 14, 15, 16, 17, 18}     // 14 sits at the 50th percentile
	rich := []float64{8, 9, 10, 11, 12, 12, 13, 13, 13, 20} // 9 of 10 at or below 14 -> 90th percentile
	a := AnalyzeOptionsChain("NIFTY", testSpot, testExpFar, testNow, qs, nil, nil, normal)
	b := AnalyzeOptionsChain("NIFTY", testSpot, testExpFar, testNow, qs, nil, nil, rich)
	require.InDelta(t, 90.0, b.IVPercentile, 1e-9)
	assert.False(t, a.IVRich)
	assert.True(t, b.IVRich)
	assert.Equal(t, a.Score, b.Score)
	assert.Equal(t, a.Direction, b.Direction)
	assert.InDelta(t, a.Confidence/2, b.Confidence, 1e-9)
	sig := BuildOptionsSignal("NIFTY", testSpot, testExpFar, qs, b, 65, RiskBudget{})
	assert.Contains(t, sig.Reason, "IV_rich")
}

// f. Max pain only counts within 2 calendar days of expiry, but is always computed.
func TestOptionsMaxPainOnlyNearExpiry(t *testing.T) {
	// Equal OI everywhere except a big PE block at +200: max pain moves above spot.
	qs := chain(
		map[float64]int{-200: 50000, -100: 50000, 0: 50000, 100: 50000, 200: 50000},
		map[float64]int{-200: 50000, -100: 50000, 0: 50000, 100: 50000, 200: 400000},
	)
	base := AnalyzeOptionsChain("NIFTY", testSpot, testExpFar, testNow, qs, nil, nil, nil)
	require.Greater(t, base.MaxPain, testSpot)
	cases := []struct {
		days   int
		active bool
	}{{0, true}, {1, true}, {2, true}, {3, false}, {7, false}}
	for _, tc := range cases {
		exp := time.Date(2026, 12, 21+tc.days, 0, 0, 0, 0, time.UTC)
		an := AnalyzeOptionsChain("NIFTY", testSpot, exp, testNow, qs, nil, nil, nil)
		assert.Equal(t, tc.active, an.MaxPainActive, "days=%d", tc.days)
		assert.Equal(t, base.MaxPain, an.MaxPain, "max pain is always stored")
		want := base.Score
		if tc.active {
			want += 0.15 // spot below max pain
		}
		assert.InDelta(t, want, an.Score, 1e-9, "days=%d", tc.days)
	}
}

// g. Strike selection respects cost, liquidity and the release gate's budget.
func TestBuildOptionsSignalRiskAwareStrike(t *testing.T) {
	budget := RiskBudget{MaxRiskPerTrade: 750, MaxPerPosition: 6500}
	// NIFTY lot 65: risk cap -> entry <= 750 / (0.30 * 65) = 38.46; position cap -> entry <= 6500 / 65 = 100.
	liquid := func(strike, bid, ask float64) clients.OptionQuote {
		return clients.OptionQuote{Symbol: "NIFTY", Strike: strike, OptionType: "CE", LTP: ask, Bid: bid, Ask: ask, OI: 50000, Volume: 5000}
	}
	atm := liquid(24500, 119, 120)  // 120 * 0.30 * 65 = 2,340 > 750 -> skipped
	near := liquid(24600, 59.5, 60) // 60 * 0.30 * 65 = 1,170 > 750 -> skipped
	wide := liquid(24700, 30, 36)   // spread (36-30)/36 = 16.7% > 5% -> skipped
	thin := liquid(24800, 29.8, 30) // OI below 10,000 -> skipped
	thin.OI = 5000
	pick := liquid(24900, 24.8, 25)    // 25 * 0.30 * 65 = 487.5 <= 750, spread 0.8% -> chosen
	further := liquid(25000, 19.9, 20) // would also fit, but is further out
	itm := liquid(24400, 179, 180)     // ITM: never on the path for CE
	bullish := OptionsAnalysis{Spot: testSpot, Score: 0.6, Confidence: 0.6, Direction: "bullish", OIPCR: 1.5}

	cases := []struct {
		name       string
		quotes     []clients.OptionQuote
		budget     RiskBudget
		wantDir    string
		wantStrike float64
		wantReason string
	}{
		{"first OTM strike that fits", []clients.OptionQuote{itm, atm, near, wide, thin, pick, further}, budget, "CE", 24900, ""},
		{"nothing fits -> WAIT", []clients.OptionQuote{itm, atm, near, wide, thin}, budget, "WAIT", 0, "needs premium <= 38.46"},
		{"zero budget keeps liquidity checks only", []clients.OptionQuote{itm, atm, near}, RiskBudget{}, "CE", 24500, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sig := BuildOptionsSignal("NIFTY", testSpot, testExpFar, tc.quotes, bullish, 65, tc.budget)
			assert.Equal(t, tc.wantDir, sig.Direction)
			assert.Equal(t, tc.wantStrike, sig.Strike)
			assert.Equal(t, 65, sig.LotSize)
			if tc.wantDir == "CE" {
				assert.InDelta(t, sig.Premium*0.70, sig.StopLoss, 0.01)
			}
			if tc.wantReason != "" {
				assert.Contains(t, sig.Reason, "no contract fits risk budget")
				assert.Contains(t, sig.Reason, tc.wantReason)
			}
		})
	}
	sig := BuildOptionsSignal("NIFTY", testSpot, testExpFar, []clients.OptionQuote{itm, atm, near, wide, thin, pick, further}, bullish, 65, budget)
	assert.InDelta(t, 25.0, sig.Premium, 1e-9, "entry is the ask")
	assert.InDelta(t, 17.5, sig.StopLoss, 1e-9)
}

// c (fallback part). Without the scrip master the agent falls back to 65 / 30.
func TestLotSizeFallback(t *testing.T) {
	assert.Equal(t, 65, LotSizeForSymbol("NIFTY"))
	assert.Equal(t, 30, LotSizeForSymbol("BANKNIFTY"))
	a := &OptionsChainAgent{}
	assert.Equal(t, 65, a.resolveLotSize(t.Context(), "NIFTY"))
	assert.Equal(t, 30, a.resolveLotSize(t.Context(), "BANKNIFTY"))
}
