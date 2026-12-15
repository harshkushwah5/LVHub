package backtest

import (
	"math"
	"math/rand"
	"sort"

	"github.com/rs/zerolog"
)

// MonteCarloResult holds distribution percentiles and ruin probability from N shuffles.
type MonteCarloResult struct {
	Simulations          int        `json:"simulations"`
	MedianFinalPnL       float64    `json:"median_final_pnl"`
	P5FinalPnL           float64    `json:"p5_final_pnl"`
	P95FinalPnL          float64    `json:"p95_final_pnl"`
	WorstDrawdown95      float64    `json:"worst_drawdown_95"`
	ProbabilityOfRuin    float64    `json:"probability_of_ruin_pct"`
	ExpectedAnnualReturn [2]float64 `json:"expected_annual_return_90ci"`
}

// MonteCarloSim runs randomized trade-order simulations.
type MonteCarloSim struct {
	log zerolog.Logger
}

// NewMonteCarloSim constructs a MonteCarloSim.
func NewMonteCarloSim(log zerolog.Logger) *MonteCarloSim {
	return &MonteCarloSim{log: log}
}

// Simulate shuffles tradePnLs 1000 times with a deterministic seed and computes risk/return bounds.
func (mc *MonteCarloSim) Simulate(tradePnLs []float64, iterations int, maxCapital float64, seed int64) MonteCarloResult {
	if iterations <= 0 {
		iterations = 1000
	}
	if maxCapital <= 0 {
		maxCapital = 15000.0
	}
	if len(tradePnLs) == 0 {
		return MonteCarloResult{Simulations: iterations}
	}
	if seed == 0 {
		seed = 42
	}
	rng := rand.New(rand.NewSource(seed))

	finalPnLs := make([]float64, iterations)
	maxDDs := make([]float64, iterations)
	ruins := 0
	buf := make([]float64, len(tradePnLs))

	for sim := 0; sim < iterations; sim++ {
		copy(buf, tradePnLs)
		rng.Shuffle(len(buf), func(i, j int) { buf[i], buf[j] = buf[j], buf[i] })

		cum, peak, maxDD := 0.0, 0.0, 0.0
		ruined := false
		for _, p := range buf {
			cum += p
			if cum > peak {
				peak = cum
			}
			if dd := peak - cum; dd > maxDD {
				maxDD = dd
			}
			if cum < -maxCapital {
				ruined = true
			}
		}
		finalPnLs[sim] = cum
		maxDDs[sim] = maxDD
		if ruined {
			ruins++
		}
	}

	sort.Float64s(finalPnLs)
	sort.Float64s(maxDDs)

	p5Idx := int(float64(iterations) * 0.05)
	p95Idx := int(float64(iterations) * 0.95)
	if p95Idx >= iterations {
		p95Idx = iterations - 1
	}

	p5 := math.Round(finalPnLs[p5Idx]*100) / 100
	p95 := math.Round(finalPnLs[p95Idx]*100) / 100
	median := math.Round(finalPnLs[iterations/2]*100) / 100
	worstDD95 := math.Round(maxDDs[p95Idx]*100) / 100
	ruinPct := math.Round((float64(ruins)/float64(iterations))*10000) / 100

	return MonteCarloResult{
		Simulations:          iterations,
		MedianFinalPnL:       median,
		P5FinalPnL:           p5,
		P95FinalPnL:          p95,
		WorstDrawdown95:      worstDD95,
		ProbabilityOfRuin:    ruinPct,
		ExpectedAnnualReturn: [2]float64{math.Round((p5/maxCapital)*10000) / 100, math.Round((p95/maxCapital)*10000) / 100},
	}
}
