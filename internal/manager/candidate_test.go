package manager

import (
	"testing"

	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/config"
	"github.com/harshkushwah5/LVHub/internal/gate"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

func TestBuildConsensusCandidateNeverUsesIndexSpot(t *testing.T) {
	// No options signal stored yet: must fall back to option premium, not NIFTY spot (~25,000).
	c := buildConsensusCandidate("CE", 0.72, nil, defaultFallbackPremium, clients.FallbackLotSize("NIFTY"))
	if c.EntryPrice != defaultFallbackPremium || c.Qty != clients.FallbackLotSize("NIFTY") {
		t.Fatalf("fallback pricing not applied: entry=%v qty=%d", c.EntryPrice, c.Qty)
	}
	if c.PositionSize >= 20000 {
		t.Fatalf("position size %v looks like it was built from index spot", c.PositionSize)
	}
	if c.StopLoss != 70.0 || c.Target != 140.0 {
		t.Fatalf("unexpected SL/target: sl=%v tgt=%v", c.StopLoss, c.Target)
	}
	if c.Confidence != 0.72 || c.Direction != "CE" || c.Symbol != "NIFTY" || c.Strategy != "consensus" {
		t.Fatalf("metadata mismatch: %+v", c)
	}
}

func TestBuildConsensusCandidatePrefersRecentOptionsSignal(t *testing.T) {
	sig := &storage.OptionsSignal{Symbol: "NIFTY", Direction: "PE", Premium: 142.5, LotSize: 65, StopLoss: 99.75}
	c := buildConsensusCandidate("PE", 0.66, sig, defaultFallbackPremium, clients.FallbackLotSize("NIFTY"))
	if c.EntryPrice != 142.5 || c.Qty != 65 || c.StopLoss != 99.75 {
		t.Fatalf("signal pricing not used: %+v", c)
	}
	if c.Target != 199.5 {
		t.Fatalf("target should be 1.4x premium, got %v", c.Target)
	}
	if want := 142.5 * 65; c.PositionSize != want {
		t.Fatalf("position size: got %v want %v", c.PositionSize, want)
	}
}

func TestBuildConsensusCandidateRepairsBadStop(t *testing.T) {
	// Stop missing or above entry -> derive a sane 30% stop instead of passing garbage to the gate.
	for _, sl := range []float64{0, -5, 200} {
		sig := &storage.OptionsSignal{Premium: 100, LotSize: 75, StopLoss: sl}
		c := buildConsensusCandidate("CE", 0.6, sig, defaultFallbackPremium, clients.FallbackLotSize("NIFTY"))
		if c.StopLoss != 70.0 {
			t.Fatalf("stop %v not repaired, got %v", sl, c.StopLoss)
		}
	}
}

func TestBuildConsensusCandidateRealisticSignalPassesGate(t *testing.T) {
	// A cheap OTM weekly contract (Rs 30 premium, lot 75, 30% stop = Rs 675 risk) fits the Rs 750 rule.
	relGate := gate.NewReleaseGate(config.RiskConfig{MaxPerPosition: 6500, MaxPositions: 3, MaxRiskPerTrade: 750, DailyLossLimit: 2000}, false)
	sig := &storage.OptionsSignal{Symbol: "NIFTY", Direction: "CE", Premium: 30, LotSize: 75, StopLoss: 21}
	c := buildConsensusCandidate("CE", 0.7, sig, defaultFallbackPremium, clients.FallbackLotSize("NIFTY"))
	dec := relGate.Evaluate(c, 0, 0)
	if !dec.Approved {
		t.Fatalf("realistic option candidate should pass the gate, reasons=%v", dec.Reasons)
	}
	if dec.Candidate.PositionSize != 2250 {
		t.Fatalf("position size: got %v want 2250", dec.Candidate.PositionSize)
	}
}
