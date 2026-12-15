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
	bull := func(name string, conf float64) agents.Agent {
		return stubAgent{
			name: name,
			rep: &agents.AgentReport{
				Agent:      name,
				Confidence: conf,
				Signals:    []agents.Signal{{Type: "test", Symbol: "NIFTY", Direction: "bullish", Strength: conf}},
			},
		}
	}
	fail := stubAgent{name: "broken", err: errors.New("api down")}

	relGate := gate.NewReleaseGate(config.RiskConfig{MaxPerPosition: 6500, MaxPositions: 3, MaxRiskPerTrade: 750, DailyLossLimit: 2000}, false)
	mgr := NewResearchManager([]agents.Agent{bull("a1", 0.7), bull("a2", 0.8), bull("a3", 0.65), fail}, nil, relGate, nil, nil, "")

	cons, err := mgr.RunCycle(context.Background())
	require.NoError(t, err)
	assert.Len(t, cons.Reports, 3)
	assert.True(t, cons.ConsensusReached)
	assert.Equal(t, "bullish", cons.Direction)
	require.NotNil(t, cons.GateDecision)
	assert.True(t, cons.GateDecision.Approved)
}
