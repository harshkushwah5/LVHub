package timeframe

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/harshkushwah5/LVHub/internal/clients"
)

func TestMTFConfluenceAndIndicators(t *testing.T) {
	candles := make([]clients.Candle, 40)
	base := time.Date(2026, 12, 1, 9, 15, 0, 0, time.UTC)
	for i := range candles {
		px := 24000.0 + float64(i)*10.0
		candles[i] = clients.Candle{Timestamp: base.Add(time.Duration(i) * time.Minute), Open: px - 5, High: px + 10, Low: px - 10, Close: px, Volume: 1000}
	}
	snap := AnalyzeTF(candles)
	assert.Equal(t, "bullish", snap.Trend)
	assert.Equal(t, "buy", snap.MACDSignal)

	res4 := ComputeConfluence("NIFTY",
		TFSnapshot{Trend: "bullish"},
		TFSnapshot{Trend: "bullish"},
		TFSnapshot{Trend: "bullish"},
		TFSnapshot{Trend: "bullish"},
	)
	assert.Equal(t, 1.0, res4.Confluence)
	assert.Equal(t, "bullish", res4.Direction)

	res3 := ComputeConfluence("NIFTY",
		TFSnapshot{Trend: "bearish"},
		TFSnapshot{Trend: "bullish"},
		TFSnapshot{Trend: "bullish"},
		TFSnapshot{Trend: "bullish"},
	)
	assert.Equal(t, 0.7, res3.Confluence)
	assert.Equal(t, "bullish", res3.Direction)

	res2 := ComputeConfluence("NIFTY",
		TFSnapshot{Trend: "bearish"},
		TFSnapshot{Trend: "bearish"},
		TFSnapshot{Trend: "bullish"},
		TFSnapshot{Trend: "bullish"},
	)
	assert.Equal(t, 0.4, res2.Confluence)
	assert.Equal(t, "neutral", res2.Direction)
}
