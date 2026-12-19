package manager

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/harshkushwah5/LVHub/internal/gate"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

func TestBuildOutboundRequestUsesMatchingOptionsSignal(t *testing.T) {
	exp := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	sig := &storage.OptionsSignal{ID: 7, Direction: "CE", Premium: 120, Strike: 25800, Expiry: exp}
	c := gate.SignalCandidate{Symbol: "NIFTY", Direction: "bullish", Strategy: "consensus", EntryPrice: 120, StopLoss: 84, Target: 168, Confidence: 0.8}

	req := buildOutboundRequest(c, "bullish", sig, 0, time.Time{}, 42)
	assert.Equal(t, "CE", req.OptionType)
	assert.Equal(t, 25800.0, req.Strike)
	assert.Equal(t, exp, req.Expiry)
	assert.Equal(t, 7, req.SourceOptionsSignalID)
	assert.Equal(t, 42, req.SourcePaperPositionID)
	assert.Equal(t, 120.0, req.EntryPrice)
}

func TestBuildOutboundRequestDropsContractOnTypeMismatch(t *testing.T) {
	sig := &storage.OptionsSignal{ID: 7, Direction: "CE", Premium: 120, Strike: 25800}
	c := gate.SignalCandidate{Symbol: "NIFTY", Direction: "bearish", EntryPrice: 120}

	req := buildOutboundRequest(c, "bearish", sig, 0, time.Time{}, 0)
	assert.Equal(t, "PE", req.OptionType)
	assert.Zero(t, req.Strike, "a CE strike must never be attached to a PE trade")
}
