package gate

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/harshkushwah5/LVHub/internal/config"
)

func TestReleaseGateScenarios(t *testing.T) {
	riskCfg := config.RiskConfig{MaxCapital: 15000, MaxPerPosition: 6500, MaxPositions: 3, MaxRiskPerTrade: 750, DailyLossLimit: 2000}
	ist, _ := time.LoadLocation("Asia/Kolkata")
	openTime := time.Date(2026, 12, 15, 11, 0, 0, 0, ist) // Tuesday 11:00 IST
	closedTime := time.Date(2026, 12, 15, 16, 0, 0, 0, ist)

	g := NewReleaseGate(riskCfg, true)
	g.nowFn = func() time.Time { return openTime }

	// Approved + oversized position reduced to 6500
	dec := g.Evaluate(SignalCandidate{Symbol: "NIFTY", EntryPrice: 100, StopLoss: 90, Qty: 100, PositionSize: 10000}, 0, 1)
	assert.True(t, dec.Approved)
	assert.True(t, dec.ReducedSize)
	assert.Equal(t, 6500.0, dec.Candidate.PositionSize)
	assert.Equal(t, 65, dec.Candidate.Qty)

	// Risk > 750 blocked
	decRisk := g.Evaluate(SignalCandidate{Symbol: "NIFTY", EntryPrice: 100, StopLoss: 70, Qty: 30, PositionSize: 3000}, 0, 1)
	assert.False(t, decRisk.Approved)

	// Daily loss kill switch
	decLoss := g.Evaluate(SignalCandidate{Symbol: "NIFTY", EntryPrice: 100, StopLoss: 95, Qty: 10, PositionSize: 1000}, 2000, 1)
	assert.False(t, decLoss.Approved)

	// Max positions >= 3
	decPos := g.Evaluate(SignalCandidate{Symbol: "NIFTY", EntryPrice: 100, StopLoss: 95, Qty: 10, PositionSize: 1000}, 0, 3)
	assert.False(t, decPos.Approved)

	// Outside market hours
	g.nowFn = func() time.Time { return closedTime }
	decClosed := g.Evaluate(SignalCandidate{Symbol: "NIFTY", EntryPrice: 100, StopLoss: 95, Qty: 10, PositionSize: 1000}, 0, 1)
	assert.False(t, decClosed.Approved)
}
