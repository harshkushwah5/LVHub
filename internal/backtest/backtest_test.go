package backtest

import (
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"

	"github.com/harshkushwah5/LVHub/internal/clients"
)

func TestBacktestWalkForwardAndMonteCarlo(t *testing.T) {
	eng := NewBacktestEngine(nil, zerolog.Nop())
	candles := make([]clients.Candle, 100)
	base := time.Date(2026, 10, 1, 9, 15, 0, 0, time.UTC)
	for i := range candles {
		px := 24000.0 + float64(i)*10.0
		if i%12 < 6 {
			px -= 150.0
		}
		candles[i] = clients.Candle{Timestamp: base.Add(time.Duration(i) * 15 * time.Minute), Open: px - 10, High: px + 30, Low: px - 30, Close: px, Volume: 10000}
	}
	res := eng.RunOnCandles(BacktestConfig{Strategy: "ma_crossover", Symbol: "NIFTY", TrainRatio: 0.7}, candles)
	assert.NotNil(t, res.TrainResult)
	assert.NotNil(t, res.TestResult)

	mc := NewMonteCarloSim(zerolog.Nop())
	pnls := make([]float64, 100)
	for i := range pnls {
		if i%3 == 0 {
			pnls[i] = -300
		} else {
			pnls[i] = 450
		}
	}
	mcRes := mc.Simulate(pnls, 1000, 15000, 42)
	assert.Equal(t, 1000, mcRes.Simulations)
	assert.Greater(t, mcRes.MedianFinalPnL, 0.0)
	assert.LessOrEqual(t, mcRes.P5FinalPnL, mcRes.P95FinalPnL)
	assert.GreaterOrEqual(t, mcRes.WorstDrawdown95, 0.0)
}
