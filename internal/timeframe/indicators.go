package timeframe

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
