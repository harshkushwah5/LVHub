package timeframe

import (
	"context"
	"math"
	"time"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// TFSnapshot summarizes trend, EMA20, RSI14, MACD signal, and momentum for one timeframe.
type TFSnapshot struct {
	Trend      string  `json:"trend"` // bullish, bearish, sideways
	EMA20      float64 `json:"ema20"`
	RSI14      float64 `json:"rsi14"`
	MACDSignal string  `json:"macd_signal"` // buy, sell, neutral
	Momentum   float64 `json:"momentum"`    // -1 to 1
}

// MTFVersion is recorded with every scorecard prediction; bump it whenever the confluence logic changes.
const MTFVersion = "2026-12-20"

// MTFResult holds 4-timeframe snapshots and overall confluence score/direction.
type MTFResult struct {
	Symbol     string     `json:"symbol"`
	TF1m       TFSnapshot `json:"tf_1m"`
	TF5m       TFSnapshot `json:"tf_5m"`
	TF15m      TFSnapshot `json:"tf_15m"`
	TFDaily    TFSnapshot `json:"tf_daily"`
	Confluence float64    `json:"confluence"`
	Direction  string     `json:"direction"`
}

// MTFAnalyzer computes multi-timeframe confluence across 1m, 5m, 15m, and daily candles.
type MTFAnalyzer struct {
	angel *clients.AngelClient
	store *storage.Store
	log   zerolog.Logger
}

// NewMTFAnalyzer constructs an MTFAnalyzer.
func NewMTFAnalyzer(angel *clients.AngelClient, store *storage.Store, log zerolog.Logger) *MTFAnalyzer {
	return &MTFAnalyzer{angel: angel, store: store, log: log}
}

// AnalyzeTF computes a TFSnapshot from a slice of candles.
func AnalyzeTF(candles []clients.Candle) TFSnapshot {
	if len(candles) == 0 {
		return TFSnapshot{Trend: "sideways", RSI14: 50, MACDSignal: "neutral"}
	}
	closes := make([]float64, len(candles))
	for i, c := range candles {
		closes[i] = c.Close
	}
	ema20 := EMA(closes, 20)
	rsi14 := RSI(closes, 14)
	_, _, hist := MACD(closes, 12, 26, 9)

	lastClose := closes[len(closes)-1]
	lastEMA := ema20[len(ema20)-1]
	lastRSI := rsi14[len(rsi14)-1]
	lastHist := hist[len(hist)-1]

	trend := "sideways"
	if lastEMA > 0 {
		diffPct := ((lastClose - lastEMA) / lastEMA) * 100.0
		if diffPct > 0.1 {
			trend = "bullish"
		} else if diffPct < -0.1 {
			trend = "bearish"
		}
	}

	macdSig := "neutral"
	if lastHist > 0 {
		macdSig = "buy"
	} else if lastHist < 0 {
		macdSig = "sell"
	}

	mom := math.Max(-1.0, math.Min(1.0, (lastRSI-50.0)/25.0))
	return TFSnapshot{
		Trend:      trend,
		EMA20:      math.Round(lastEMA*100) / 100,
		RSI14:      math.Round(lastRSI*100) / 100,
		MACDSignal: macdSig,
		Momentum:   math.Round(mom*1000) / 1000,
	}
}

// ComputeConfluence scores agreement across 1m, 5m, 15m, daily (higher TF wins ties).
func ComputeConfluence(symbol string, tf1m, tf5m, tf15m, tfDaily TFSnapshot) MTFResult {
	tfs := []TFSnapshot{tfDaily, tf15m, tf5m, tf1m} // ordered highest -> lowest for tie-break
	bull, bear := 0, 0
	for _, tf := range tfs {
		switch tf.Trend {
		case "bullish":
			bull++
		case "bearish":
			bear++
		}
	}

	maxAgree := bull
	dir := "bullish"
	if bear > bull {
		maxAgree = bear
		dir = "bearish"
	} else if bear == bull {
		// Higher timeframe wins ties
		dir = "neutral"
		for _, tf := range tfs {
			if tf.Trend == "bullish" || tf.Trend == "bearish" {
				dir = tf.Trend
				break
			}
		}
	}

	conf := 0.2
	switch maxAgree {
	case 4:
		conf = 1.0
	case 3:
		conf = 0.7
	case 2:
		conf = 0.4
	}
	if conf < 0.7 {
		dir = "neutral"
	}

	return MTFResult{
		Symbol:     symbol,
		TF1m:       tf1m,
		TF5m:       tf5m,
		TF15m:      tf15m,
		TFDaily:    tfDaily,
		Confluence: conf,
		Direction:  dir,
	}
}

// Analyze fetches 1m, 5m, 15m, and daily candles from Angel and stores multi_tf_analysis.
func (a *MTFAnalyzer) Analyze(ctx context.Context, symbol, token string) (MTFResult, error) {
	now := time.Now().UTC()
	c1, c1Err := a.angel.GetHistoricalCandles(ctx, "NSE", symbol, token, "ONE_MINUTE", now.Add(-2*time.Hour), now)
	if c1Err != nil {
		a.log.Warn().Err(c1Err).Msg("get historical candles failed")
	}
	c5, c5Err := a.angel.GetHistoricalCandles(ctx, "NSE", symbol, token, "FIVE_MINUTE", now.Add(-2*24*time.Hour), now)
	if c5Err != nil {
		a.log.Warn().Err(c5Err).Msg("get historical candles failed")
	}
	c15, c15Err := a.angel.GetHistoricalCandles(ctx, "NSE", symbol, token, "FIFTEEN_MINUTE", now.Add(-5*24*time.Hour), now)
	if c15Err != nil {
		a.log.Warn().Err(c15Err).Msg("get historical candles failed")
	}
	cd, cdErr := a.angel.GetHistoricalCandles(ctx, "NSE", symbol, token, "ONE_DAY", now.Add(-35*24*time.Hour), now)
	if cdErr != nil {
		a.log.Warn().Err(cdErr).Msg("get historical candles failed")
	}

	res := ComputeConfluence(symbol, AnalyzeTF(c1), AnalyzeTF(c5), AnalyzeTF(c15), AnalyzeTF(cd))
	if a.store != nil {
		if err := a.store.InsertMTFAnalysis(ctx, storage.MTFAnalysis{
			Symbol:          symbol,
			TF1m:            map[string]any{"trend": res.TF1m.Trend, "ema20": res.TF1m.EMA20, "rsi14": res.TF1m.RSI14},
			TF5m:            map[string]any{"trend": res.TF5m.Trend, "ema20": res.TF5m.EMA20, "rsi14": res.TF5m.RSI14},
			TF15m:           map[string]any{"trend": res.TF15m.Trend, "ema20": res.TF15m.EMA20, "rsi14": res.TF15m.RSI14},
			TFDaily:         map[string]any{"trend": res.TFDaily.Trend, "ema20": res.TFDaily.EMA20, "rsi14": res.TFDaily.RSI14},
			ConfluenceScore: res.Confluence,
			Direction:       res.Direction,
		}); err != nil {
			a.log.Warn().Err(err).Msg("insert mtf analysis failed")
		}
	}
	return res, nil
}
