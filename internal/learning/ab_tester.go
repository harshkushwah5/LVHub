package learning

import (
	"context"
	"fmt"
	"math"
	"sync"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

// ABStore abstracts PostgreSQL ab_tests operations for testability.
type ABStore interface {
	CreateABTest(ctx context.Context, testName string, variantA, variantB map[string]any) (int, error)
	RecordABResult(ctx context.Context, testID int, variant string, won bool, pnl float64) error
	GetRunningTests(ctx context.Context) ([]storage.ABTest, error)
	EndTest(ctx context.Context, testID int, winner string) error
}

// ABResult summarizes statistical significance of an A/B test.
type ABResult struct {
	TestID      int     `json:"test_id"`
	Winner      string  `json:"winner"` // A, B, or none
	Significant bool    `json:"significant"`
	PValue      float64 `json:"p_value_estimate"`
	Confidence  float64 `json:"confidence"`
	SamplesA    int     `json:"samples_a"`
	SamplesB    int     `json:"samples_b"`
}

// ABTester manages paper-mode A/B tests between two strategy parameter variants.
type ABTester struct {
	store ABStore
	tuner *ParamTuner
	log   zerolog.Logger

	mu       sync.Mutex
	outcomes map[int]map[string][]float64
}

// NewABTester constructs an ABTester.
func NewABTester(store ABStore, tuner *ParamTuner, log zerolog.Logger) *ABTester {
	return &ABTester{
		store:    store,
		tuner:    tuner,
		log:      log,
		outcomes: make(map[int]map[string][]float64),
	}
}

// CreateTest creates a new running A/B test.
func (ab *ABTester) CreateTest(ctx context.Context, name string, variantA, variantB map[string]any) (int, error) {
	return ab.store.CreateABTest(ctx, name, variantA, variantB)
}

// RecordOutcome records one trade result for variant "A" or "B".
func (ab *ABTester) RecordOutcome(ctx context.Context, testID int, variant string, won bool, pnl float64) error {
	ab.mu.Lock()
	if ab.outcomes[testID] == nil {
		ab.outcomes[testID] = map[string][]float64{"A": nil, "B": nil}
	}
	key := "A"
	if variant == "B" || variant == "b" {
		key = "B"
	}
	ab.outcomes[testID][key] = append(ab.outcomes[testID][key], pnl)
	ab.mu.Unlock()

	if ab.store != nil {
		return ab.store.RecordABResult(ctx, testID, key, won, pnl)
	}
	return nil
}

// EvaluateSignificance computes significance from two slices of PnLs (min 50 samples per variant).
func EvaluateSignificance(testID int, aPnLs, bPnLs []float64) *ABResult {
	res := &ABResult{TestID: testID, Winner: "none", PValue: 1.0, SamplesA: len(aPnLs), SamplesB: len(bPnLs)}
	if len(aPnLs) < 50 || len(bPnLs) < 50 {
		return res
	}
	aAvg, aStd := meanStd(aPnLs)
	bAvg, bStd := meanStd(bPnLs)
	maxStd := math.Max(aStd, bStd)

	diff := math.Abs(aAvg - bAvg)
	if diff > 0.5*maxStd && (len(aPnLs)+len(bPnLs)) > 50 {
		res.Significant = true
		if aAvg > bAvg {
			res.Winner = "A"
		} else {
			res.Winner = "B"
		}
		se := math.Sqrt((aStd*aStd)/float64(len(aPnLs)) + (bStd*bStd)/float64(len(bPnLs)))
		if se > 0 {
			z := diff / se
			res.PValue = math.Round(math.Erfc(z/math.Sqrt2)*10000) / 10000
		} else {
			res.PValue = 0.01
		}
		res.Confidence = math.Round((1.0-res.PValue)*1000) / 1000
	}
	return res
}

// CheckSignificance checks statistical significance for testID.
func (ab *ABTester) CheckSignificance(ctx context.Context, testID int) (*ABResult, error) {
	ab.mu.Lock()
	m := ab.outcomes[testID]
	var aPnLs, bPnLs []float64
	if m != nil {
		aPnLs = append([]float64(nil), m["A"]...)
		bPnLs = append([]float64(nil), m["B"]...)
	}
	ab.mu.Unlock()
	return EvaluateSignificance(testID, aPnLs, bPnLs), nil
}

// ProposeConclusion says what ConcludeTest would do, without ending the test or registering a
// variant: "" when the test would keep running.
func (ab *ABTester) ProposeConclusion(ctx context.Context, testID int) (string, error) {
	res, err := ab.CheckSignificance(ctx, testID)
	if err != nil {
		return "", err
	}
	switch {
	case res.Significant:
		return fmt.Sprintf("variant %s wins (A n=%d, B n=%d)", res.Winner, res.SamplesA, res.SamplesB), nil
	case res.SamplesA+res.SamplesB >= 100:
		return fmt.Sprintf("inconclusive after %d samples", res.SamplesA+res.SamplesB), nil
	}
	return "", nil
}

// ConcludeTest ends the test if significant or >=100 samples, promoting the winning variant.
func (ab *ABTester) ConcludeTest(ctx context.Context, testID int, strategyName string) (*storage.ParamConfig, error) {
	res, err := ab.CheckSignificance(ctx, testID)
	if err != nil {
		return nil, err
	}
	if !res.Significant && (res.SamplesA+res.SamplesB) < 100 {
		return nil, nil
	}
	if !res.Significant {
		if ab.store != nil {
			_ = ab.store.EndTest(ctx, testID, "inconclusive")
		}
		return nil, nil
	}

	if ab.store != nil {
		_ = ab.store.EndTest(ctx, testID, res.Winner)
		tests, _ := ab.store.GetRunningTests(ctx)
		for _, t := range tests {
			if t.ID == testID && ab.tuner != nil {
				params := t.VariantA
				if res.Winner == "B" {
					params = t.VariantB
				}
				id, regErr := ab.tuner.RegisterVariant(ctx, strategyName, params)
				if regErr == nil {
					return &storage.ParamConfig{ID: id, StrategyName: strategyName, Params: params, IsActive: true}, nil
				}
			}
		}
	}
	return nil, nil
}

func meanStd(vals []float64) (float64, float64) {
	if len(vals) == 0 {
		return 0, 0
	}
	var sum float64
	for _, v := range vals {
		sum += v
	}
	mean := sum / float64(len(vals))
	var ss float64
	for _, v := range vals {
		d := v - mean
		ss += d * d
	}
	return mean, math.Sqrt(ss / float64(len(vals)))
}
