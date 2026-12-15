package timeframe

import (
	"math"

	"github.com/harshkushwah5/LVHub/internal/clients"
)

// EMA computes standard Exponential Moving Average series.
func EMA(values []float64, period int) []float64 {
	n := len(values)
	out := make([]float64, n)
	if n == 0 || period <= 0 {
		return out
	}
	k := 2.0 / float64(period+1)
	out[0] = values[0]
	for i := 1; i < n; i++ {
		out[i] = values[i]*k + out[i-1]*(1.0-k)
	}
	return out
}

// RSI computes Wilder's Relative Strength Index series.
func RSI(closes []float64, period int) []float64 {
	n := len(closes)
	out := make([]float64, n)
	if n <= period || period <= 0 {
		for i := range out {
			out[i] = 50.0
		}
		return out
	}
	var sumG, sumL float64
	for i := 1; i <= period; i++ {
		d := closes[i] - closes[i-1]
		if d >= 0 {
			sumG += d
		} else {
			sumL -= d
		}
		out[i] = 50.0
	}
	avgG := sumG / float64(period)
	avgL := sumL / float64(period)
	out[period] = calcRSIVal(avgG, avgL)
	for i := period + 1; i < n; i++ {
		d := closes[i] - closes[i-1]
		g, l := 0.0, 0.0
		if d >= 0 {
			g = d
		} else {
			l = -d
		}
		avgG = (avgG*float64(period-1) + g) / float64(period)
		avgL = (avgL*float64(period-1) + l) / float64(period)
		out[i] = calcRSIVal(avgG, avgL)
	}
	return out
}

func calcRSIVal(avgG, avgL float64) float64 {
	if avgL == 0 {
		if avgG == 0 {
			return 50.0
		}
		return 100.0
	}
	rs := avgG / avgL
	return 100.0 - (100.0 / (1.0 + rs))
}

// MACD computes macdLine, signalLine, and histogram.
func MACD(closes []float64, fast, slow, signal int) (macdLine, signalLine, histogram []float64) {
	n := len(closes)
	macdLine = make([]float64, n)
	emaFast := EMA(closes, fast)
	emaSlow := EMA(closes, slow)
	for i := 0; i < n; i++ {
		macdLine[i] = emaFast[i] - emaSlow[i]
	}
	signalLine = EMA(macdLine, signal)
	histogram = make([]float64, n)
	for i := 0; i < n; i++ {
		histogram[i] = macdLine[i] - signalLine[i]
	}
	return macdLine, signalLine, histogram
}

// VWAP computes cumulative session VWAP series.
func VWAP(candles []clients.Candle) []float64 {
	out := make([]float64, len(candles))
	var pvSum, volSum float64
	for i, c := range candles {
		typ := (c.High + c.Low + c.Close) / 3.0
		pvSum += typ * float64(c.Volume)
		volSum += float64(c.Volume)
		if volSum > 0 {
			out[i] = pvSum / volSum
		} else {
			out[i] = c.Close
		}
	}
	return out
}

// ATR computes Average True Range series.
func ATR(candles []clients.Candle, period int) []float64 {
	n := len(candles)
	out := make([]float64, n)
	if n < 2 || period <= 0 {
		return out
	}
	trs := make([]float64, n)
	for i := 1; i < n; i++ {
		hi, lo, prev := candles[i].High, candles[i].Low, candles[i-1].Close
		trs[i] = math.Max(hi-lo, math.Max(math.Abs(hi-prev), math.Abs(lo-prev)))
	}
	var sum float64
	limit := period
	if limit >= n {
		limit = n - 1
	}
	for i := 1; i <= limit; i++ {
		sum += trs[i]
	}
	atr := sum / float64(limit)
	out[limit] = atr
	for i := limit + 1; i < n; i++ {
		atr = (atr*float64(period-1) + trs[i]) / float64(period)
		out[i] = atr
	}
	return out
}

// Bollinger computes upper, middle, and lower Bollinger Bands.
func Bollinger(closes []float64, period int, stdDev float64) (upper, middle, lower []float64) {
	n := len(closes)
	upper = make([]float64, n)
	middle = make([]float64, n)
	lower = make([]float64, n)
	if n == 0 || period <= 0 {
		return
	}
	for i := 0; i < n; i++ {
		start := i - period + 1
		if start < 0 {
			start = 0
		}
		cnt := float64(i - start + 1)
		var sum float64
		for j := start; j <= i; j++ {
			sum += closes[j]
		}
		mean := sum / cnt
		var ss float64
		for j := start; j <= i; j++ {
			d := closes[j] - mean
			ss += d * d
		}
		sd := math.Sqrt(ss / cnt)
		middle[i] = mean
		upper[i] = mean + stdDev*sd
		lower[i] = mean - stdDev*sd
	}
	return upper, middle, lower
}
