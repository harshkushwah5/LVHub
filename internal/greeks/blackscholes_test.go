package greeks

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestBlackScholesGreeksKnownValues(t *testing.T) {
	// ATM Call: S=100, K=100, T=30/365, IV=0.20, r=0.065
	ce := Compute(GreeksInput{
		Spot:       100,
		Strike:     100,
		TTE:        30.0 / 365.0,
		IV:         0.20,
		Rate:       0.065,
		OptionType: "CE",
	})
	assert.InDelta(t, 0.548, ce.Delta, 0.015)
	assert.InDelta(t, 0.069, ce.Gamma, 0.01)
	assert.Less(t, ce.Theta, 0.0)
	assert.InDelta(t, 0.113, ce.Vega, 0.015)

	pe := Compute(GreeksInput{
		Spot:       100,
		Strike:     100,
		TTE:        30.0 / 365.0,
		IV:         0.20,
		Rate:       0.065,
		OptionType: "PE",
	})
	assert.InDelta(t, ce.Delta-1.0, pe.Delta, 0.001)
}
