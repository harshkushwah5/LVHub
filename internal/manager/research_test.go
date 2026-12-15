package manager

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/agents"
	"github.com/harshkushwah5/LVHub/internal/config"
	"github.com/harshkushwah5/LVHub/internal/gate"
)

type stubAgent struct {
	name string
	rep  *agents.AgentReport
	err  error
}

func (s stubAgent) Name() string { return s.name }
func (s stubAgent) Run(ctx context.Context) (*agents.AgentReport, error) {
	return s.rep, s.err
}

func TestResearchManagerConcurrentAndConsensus(t *testing.T) {
	makeAgent := func(name, dir string, conf float64) agents.Agent {
		return stubAgent{
			name: name,
			rep: &agents.AgentReport{
				Agent:      name,
				Confidence: conf,
				Signals:    []agents.Signal{{Type: "test", Symbol: "NIFTY", Direction: dir, Strength: conf}},
			},
		}
	}
	fail := stubAgent{name: "broken", err: errors.New("api down")}

	relGate := gate.NewReleaseGate(config.RiskConfig{MaxPerPosition: 6500, MaxPositions: 3, MaxRiskPerTrade: 750, DailyLossLimit: 2000}, false)

	// 3 agree -> recommendation
	mgr3 := NewResearchManager([]agents.Agent{
		makeAgent("a1", "bullish", 0.7),
		makeAgent("a2", "bullish", 0.8),
		makeAgent("a3", "bullish", 0.65),
		fail,
	}, nil, relGate, nil, nil, "")

	cons3, err := mgr3.RunCycle(context.Background())
	require.NoError(t, err)
	assert.Len(t, cons3.Reports, 3)
	assert.True(t, cons3.ConsensusReached)
	assert.Equal(t, "bullish", cons3.Direction)
	require.NotNil(t, cons3.GateDecision)
	assert.True(t, cons3.GateDecision.Approved)

	// 2 agree -> no recommendation
	mgr2 := NewResearchManager([]agents.Agent{
		makeAgent("a1", "bullish", 0.8),
		makeAgent("a2", "bullish", 0.8),
		makeAgent("a3", "bearish", 0.7),
		makeAgent("a4", "neutral", 0.6),
	}, nil, relGate, nil, nil, "")

	cons2, err := mgr2.RunCycle(context.Background())
	require.NoError(t, err)
	assert.False(t, cons2.ConsensusReached)
	assert.Nil(t, cons2.GateDecision)
}
