package backfill

import (
	"context"
	"math"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/greeks"
)

// IVComputer computes missing implied_vol values on historical_option_eod rows via Black-Scholes Newton-Raphson.
type IVComputer struct {
	store     BackfillStorer
	batchSize int
	maxIter   int
	log       zerolog.Logger
}

// NewIVComputer constructs an IVComputer.
func NewIVComputer(store BackfillStorer, log zerolog.Logger) *IVComputer {
	return &IVComputer{store: store, batchSize: 1000, maxIter: 50, log: log}
}

// ComputeMissingIV populates implied_vol for up to batchSize EOD option rows where implied_vol IS NULL.
func (c *IVComputer) ComputeMissingIV(ctx context.Context) (int, error) {
	rows, err := c.store.GetOptionsNeedingIV(ctx, c.batchSize)
	if err != nil {
		return 0, err
	}

	computed := 0
	for _, row := range rows {
		spot, err := c.store.GetHistoricalSpotClose(ctx, row.Symbol, row.TradeDate)
		if err != nil || spot <= 0 {
			continue
		}
		tte := row.Expiry.Sub(row.TradeDate).Hours() / (24.0 * 365.0)
		if tte <= 0 {
			continue
		}
		px := row.Close
		if px <= 0 {
			px = row.SettlePrice
		}
		if px <= 0 {
			continue
		}

		iv := inverseBlackScholes(px, spot, row.Strike, tte, 0.065, row.OptionType, c.maxIter)
		if math.IsNaN(iv) || iv <= 0 || iv > 2.0 {
			continue
		}
		if err := c.store.UpdateOptionIV(ctx, row.ID, iv); err == nil {
			computed++
		}
	}
	return computed, nil
}

// inverseBlackScholes solves BSPrice(sigma) == marketPrice using Newton-Raphson.
func inverseBlackScholes(marketPrice, spot, strike, tte, rate float64, optType string, maxIter int) float64 {
	if marketPrice <= 0 || spot <= 0 || strike <= 0 || tte <= 0 {
		return math.NaN()
	}
	if maxIter <= 0 {
		maxIter = 50
	}
	sigma := 0.30
	for i := 0; i < maxIter; i++ {
		price := greeks.BSPrice(spot, strike, tte, sigma, rate, optType)
		vega := greeks.BSVega(spot, strike, tte, sigma, rate)
		if math.Abs(vega) < 1e-8 {
			break
		}
		diff := price - marketPrice
		if math.Abs(diff) < 0.01 {
			return sigma
		}
		// BSVega returns price change per 1% (0.01) IV, so vega*100 is dPrice/dSigma.
		sigma -= diff / (vega * 100.0)
		if sigma < 0.01 || sigma > 5.0 {
			return math.NaN()
		}
	}
	return sigma
}
