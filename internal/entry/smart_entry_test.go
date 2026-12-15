package entry

import (
	"context"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
)

func TestSmartEntryChecks(t *testing.T) {
	se := New(nil, nil, nil, zerolog.Nop())
	ctx := context.Background()

	valid := EntryCandidate{
		Symbol:        "NIFTY",
		Direction:     "bullish",
		LTP:           100.1,
		VWAP:          100.0,
		BarVolume:     1500,
		AvgVolume20:   1000,
		Bid:           100.05,
		Ask:           100.10,
		IsOption:      true,
		Delta:         0.50,
		MTFConfluence: 0.7,
	}
	res := se.Check(ctx, valid)
	assert.True(t, res.Passed)
	assert.Greater(t, res.SuggestedPrice, 100.1)

	// Fail delta check
	badDelta := valid
	badDelta.Delta = 0.15
	assert.False(t, se.Check(ctx, badDelta).Passed)

	// Fail volume check
	badVol := valid
	badVol.BarVolume = 900
	assert.False(t, se.Check(ctx, badVol).Passed)

	// Fail MTF confluence
	badMTF := valid
	badMTF.MTFConfluence = 0.3
	assert.False(t, se.Check(ctx, badMTF).Passed)
}
