package agents

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

func TestOptionsChainScoringBullishAndBearish(t *testing.T) {
	// Bullish scenario:
	// maxCallOIStrike (24600) > spot (24450) (+0.15)
	// maxPutOIStrike (24400) < spot (+0.15)
	// long_buildup (+0.30), PCR > 1.2 (+0.25), PCR rising (+0.10), spot < maxPain (+0.15)
	bullQuotes := []clients.OptionQuote{
		{Symbol: "NIFTY", Strike: 24400, OptionType: "CE", OI: 100, IV: 12.0, LTP: 160},
		{Symbol: "NIFTY", Strike: 24400, OptionType: "PE", OI: 700, IV: 14.0, LTP: 60},
		{Symbol: "NIFTY", Strike: 24500, OptionType: "CE", OI: 400, IV: 12.0, LTP: 100},
		{Symbol: "NIFTY", Strike: 24500, OptionType: "PE", OI: 400, IV: 14.0, LTP: 100},
		{Symbol: "NIFTY", Strike: 24600, OptionType: "CE", OI: 600, IV: 12.0, LTP: 60},
		{Symbol: "NIFTY", Strike: 24600, OptionType: "PE", OI: 100, IV: 14.0, LTP: 160},
	}
	prevSnapBull := []storage.OptionsSnapshotRow{{OI: 500, LTP: 100}}
	bull := AnalyzeOptionsChain("NIFTY", 24450.0, bullQuotes, prevSnapBull, []float64{1.2, 0.9}, []float64{18, 20, 22})
	assert.Greater(t, bull.Score, 0.2)
	assert.Equal(t, "bullish", bull.Direction)

	// Bearish scenario:
	// maxCallOIStrike (24400) < spot (24650), maxPutOIStrike (24600) > spot
	// short_buildup (-0.30), PCR < 0.7 (-0.25), IV pct > 80 (-0.20), skew > 0 (-0.10), spot > maxPain (-0.15)
	bearQuotes := []clients.OptionQuote{
		{Symbol: "NIFTY", Strike: 24400, OptionType: "CE", OI: 1000, IV: 18.0, LTP: 20},
		{Symbol: "NIFTY", Strike: 24400, OptionType: "PE", OI: 100, IV: 14.0, LTP: 10},
		{Symbol: "NIFTY", Strike: 24600, OptionType: "CE", OI: 200, IV: 18.0, LTP: 10},
		{Symbol: "NIFTY", Strike: 24600, OptionType: "PE", OI: 300, IV: 14.0, LTP: 20},
	}
	prevSnapBear := []storage.OptionsSnapshotRow{{OI: 500, LTP: 500}}
	bear := AnalyzeOptionsChain("NIFTY", 24650.0, bearQuotes, prevSnapBear, []float64{0.9, 1.0}, []float64{10, 11, 12, 13, 14})
	assert.Less(t, bear.Score, -0.2)
	assert.Equal(t, "bearish", bear.Direction)
}
