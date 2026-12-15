package agents

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/clients"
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

	sig := BuildOptionsSignal("NIFTY", 24510, expiry, quotes, an)
	assert.Equal(t, "WAIT", sig.Direction)
	assert.InDelta(t, 25.0, sig.Confidence, 0.01)
	assert.Equal(t, 75, sig.LotSize)
	assert.NotEmpty(t, sig.Reason)
}

func TestBuildOptionsSignalCEAndPESelection(t *testing.T) {
	expiry := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	quotes := []clients.OptionQuote{
		{Symbol: "NIFTY", Strike: 24400, OptionType: "CE", LTP: 210.0, Bid: 208.0, Ask: 212.0},
		{Symbol: "NIFTY", Strike: 24500, OptionType: "CE", LTP: 140.0, Bid: 139.0, Ask: 141.0},
		{Symbol: "NIFTY", Strike: 24600, OptionType: "CE", LTP: 85.0, Bid: 84.0, Ask: 86.0},
		{Symbol: "NIFTY", Strike: 24500, OptionType: "PE", LTP: 130.0, Bid: 129.0, Ask: 131.0},
		{Symbol: "NIFTY", Strike: 24400, OptionType: "PE", LTP: 75.0, Bid: 74.0, Ask: 76.0},
	}

	t.Run("bullish selects CE ATM/ATM+1 with 0.7 stop loss", func(t *testing.T) {
		an := OptionsAnalysis{
			Symbol:     "NIFTY",
			Spot:       24510,
			OIPCR:      1.45,
			Buildup:    "long_buildup",
			MaxPain:    24600,
			ATMIV:      14.2,
			Score:      0.72,
			Direction:  "bullish",
			Confidence: 0.72,
		}
		sig := BuildOptionsSignal("NIFTY", 24510, expiry, quotes, an)
		assert.Equal(t, "CE", sig.Direction)
		assert.InDelta(t, 72.0, sig.Confidence, 0.01)
		assert.Equal(t, 75, sig.LotSize)
		assert.True(t, sig.Strike == 24500 || sig.Strike == 24600, "expected ATM or ATM+1 CE strike, got %.0f", sig.Strike)
		assert.Positive(t, sig.Premium)
		assert.InDelta(t, sig.Premium*0.7, sig.StopLoss, 0.01)
		assert.Contains(t, sig.Reason, "long_buildup")
		assert.Contains(t, sig.Reason, "PCR_oversold")
	})

	t.Run("bearish selects PE ATM/ATM-1 with 0.7 stop loss", func(t *testing.T) {
		an := OptionsAnalysis{
			Symbol:     "BANKNIFTY",
			Spot:       24490,
			OIPCR:      0.68,
			Buildup:    "short_buildup",
			MaxPain:    24400,
			ATMIV:      16.0,
			Score:      -0.65,
			Direction:  "bearish",
			Confidence: 0.65,
		}
		sig := BuildOptionsSignal("BANKNIFTY", 24490, expiry, quotes, an)
		assert.Equal(t, "PE", sig.Direction)
		assert.InDelta(t, 65.0, sig.Confidence, 0.01)
		assert.Equal(t, 15, sig.LotSize)
		assert.True(t, sig.Strike == 24500 || sig.Strike == 24400, "expected ATM or ATM-1 PE strike, got %.0f", sig.Strike)
		assert.Positive(t, sig.Premium)
		assert.InDelta(t, sig.Premium*0.7, sig.StopLoss, 0.01)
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

	snap := BuildOptionsSnapshot("NIFTY", exp, oq)
	require.Equal(t, "NIFTY", snap.Symbol)
	assert.Equal(t, "12345", snap.Token)
	assert.Equal(t, 75, snap.LotSize)
	assert.InDelta(t, 98.0, snap.Bid, 0.001)
	assert.InDelta(t, 102.0, snap.Ask, 0.001)
	// spread = (102 - 98) / 100 * 100 = 4.0%
	assert.InDelta(t, 4.0, snap.SpreadPct, 0.001)
	assert.InDelta(t, 0.0, ComputeSpreadPct(100, 0), 0.001)
	assert.Equal(t, 15, LotSizeForSymbol("BANKNIFTY"))
}
