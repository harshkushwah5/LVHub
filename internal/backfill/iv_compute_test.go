package backfill

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/greeks"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

func TestInverseBlackScholesAndComputeMissingIV(t *testing.T) {
	spot := 24500.0
	strike := 24500.0
	tte := 30.0 / 365.0
	rate := 0.065
	trueIV := 0.18

	mktPrice := greeks.BSPrice(spot, strike, tte, trueIV, rate, "CE")
	solvedIV := inverseBlackScholes(mktPrice, spot, strike, tte, rate, "CE", 50)
	assert.InDelta(t, trueIV, solvedIV, 0.002)

	// Unrealistic inputs -> NaN
	assert.True(t, math.IsNaN(inverseBlackScholes(-10, spot, strike, tte, rate, "CE", 50)))
	assert.True(t, math.IsNaN(inverseBlackScholes(0, spot, strike, tte, rate, "CE", 50)))

	// ComputeMissingIV only updates rows where ImpliedVol == nil
	st := newMockBackfillStore()
	st.spotPx["NIFTY"] = spot
	existingIV := 0.20
	td := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	exp := td.Add(30 * 24 * time.Hour)
	st.optEOD = []storage.HistoricalOptionEOD{
		{ID: 1, TradeDate: td, Symbol: "NIFTY", Expiry: exp, Strike: strike, OptionType: "CE", Close: mktPrice, ImpliedVol: nil},
		{ID: 2, TradeDate: td, Symbol: "NIFTY", Expiry: exp, Strike: strike, OptionType: "PE", Close: mktPrice, ImpliedVol: &existingIV},
	}

	ivc := NewIVComputer(st, zerolog.Nop())
	n, err := ivc.ComputeMissingIV(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.InDelta(t, trueIV, st.updated[1], 0.002)
	_, has2 := st.updated[2]
	assert.False(t, has2)
}
