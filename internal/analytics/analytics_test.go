package analytics

import (
	"context"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/clients"
)

func TestSRDetectorMergesThreeSwingHighsToStrengthThree(t *testing.T) {
	det := NewSRDetector(nil, nil, zerolog.Nop())
	candles := make([]clients.Candle, 25)
	for i := range candles {
		candles[i] = clients.Candle{High: 24200, Low: 24000, Close: 24100}
	}
	// 3 swing highs near 24500 (within 0.3%)
	candles[4].High = 24500
	candles[11].High = 24510
	candles[18].High = 24495

	levels := det.DetectFromCandles(context.Background(), "NIFTY", "15m", 24150, candles)
	var res *DetectedLevel
	for i := range levels {
		if levels[i].LevelType == "resistance" {
			res = &levels[i]
			break
		}
	}
	require.NotNil(t, res)
	assert.Equal(t, 3, res.Strength)

	ba := NewBreadthAnalyzer(nil, nil, zerolog.Nop())
	sum := ba.ComputeBreadth(context.Background(), []clients.Quote{
		{LTP: 105, Close: 100},
		{LTP: 110, Close: 100},
		{LTP: 102, Close: 100},
		{LTP: 98, Close: 100},
	})
	assert.Equal(t, 3, sum.Advances)
	assert.Equal(t, 1, sum.Declines)
	assert.True(t, sum.BreadthThrust)
}
