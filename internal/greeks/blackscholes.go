package greeks

import "math"

// GreeksInput holds Black-Scholes parameters for European option Greeks.
type GreeksInput struct {
	Spot       float64 // S
	Strike     float64 // K
	TTE        float64 // Time to expiry in years (days / 365)
	IV         float64 // Implied volatility as decimal (e.g., 0.18)
	Rate       float64 // Risk-free rate (default 0.065 for India)
	OptionType string  // "CE" or "PE"
}

// Greeks holds Delta, Gamma, Theta (per-day), and Vega (per 1% IV change).
type Greeks struct {
	Delta float64 `json:"delta"`
	Gamma float64 `json:"gamma"`
	Theta float64 `json:"theta"`
	Vega  float64 `json:"vega"`
}

// Compute calculates Black-Scholes Delta, Gamma, Theta (per-day), and Vega (per 1% IV).
func Compute(in GreeksInput) Greeks {
	if in.Spot <= 0 || in.Strike <= 0 || in.TTE <= 0 || in.IV <= 0 {
		return Greeks{}
	}
	if in.Rate == 0 {
		in.Rate = 0.065
	}

	d1Val := d1(in.Spot, in.Strike, in.TTE, in.IV, in.Rate)
	d2Val := d2(d1Val, in.IV, in.TTE)
	sqrtT := math.Sqrt(in.TTE)
	pdf := normPDF(d1Val)

	delta := normCDF(d1Val)
	thetaAnnual := -(in.Spot*pdf*in.IV)/(2.0*sqrtT) - in.Rate*in.Strike*math.Exp(-in.Rate*in.TTE)*normCDF(d2Val)
	if in.OptionType == "PE" {
		delta = delta - 1.0
		thetaAnnual = -(in.Spot*pdf*in.IV)/(2.0*sqrtT) + in.Rate*in.Strike*math.Exp(-in.Rate*in.TTE)*normCDF(-d2Val)
	}

	gamma := pdf / (in.Spot * in.IV * sqrtT)
	vega := (in.Spot * pdf * sqrtT) / 100.0
	theta := thetaAnnual / 365.0

	return Greeks{
		Delta: math.Round(delta*10000) / 10000,
		Gamma: math.Round(gamma*1000000) / 1000000,
		Theta: math.Round(theta*10000) / 10000,
		Vega:  math.Round(vega*10000) / 10000,
	}
}

func d1(s, k, tte, iv, r float64) float64 {
	return (math.Log(s/k) + (r+0.5*iv*iv)*tte) / (iv * math.Sqrt(tte))
}

func d2(d1Val, iv, tte float64) float64 {
	return d1Val - iv*math.Sqrt(tte)
}

func normCDF(x float64) float64 {
	return 0.5 * math.Erfc(-x/math.Sqrt2)
}

func normPDF(x float64) float64 {
	return math.Exp(-0.5*x*x) / math.Sqrt(2.0*math.Pi)
}

// BSPrice computes the Black-Scholes European option price.
func BSPrice(spot, strike, tte, iv, rate float64, optType string) float64 {
	if spot <= 0 || strike <= 0 || tte <= 0 || iv <= 0 {
		return 0
	}
	d1Val := d1(spot, strike, tte, iv, rate)
	d2Val := d2(d1Val, iv, tte)
	disc := math.Exp(-rate * tte)
	if optType == "PE" {
		return strike*disc*normCDF(-d2Val) - spot*normCDF(-d1Val)
	}
	return spot*normCDF(d1Val) - strike*disc*normCDF(d2Val)
}

// BSVega computes Black-Scholes Vega per 1% IV change.
func BSVega(spot, strike, tte, iv, rate float64) float64 {
	if spot <= 0 || strike <= 0 || tte <= 0 || iv <= 0 {
		return 0
	}
	d1Val := d1(spot, strike, tte, iv, rate)
	return (spot * normPDF(d1Val) * math.Sqrt(tte)) / 100.0
}
