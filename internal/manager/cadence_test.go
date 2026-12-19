package manager

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/agents"
)

func rep(name, dir string, conf float64) *agents.AgentReport {
	return &agents.AgentReport{Agent: name, Confidence: conf,
		Signals: []agents.Signal{{Type: "t", Symbol: "NIFTY", Direction: dir, Strength: conf}}}
}

func TestConsensusConfidenceIsMeanOfAgreeingAgents(t *testing.T) {
	// Three bullish at 0.7, 0.6, 0.5 and a non-voting tester at 0.95.
	// Mean of the agreeing three = (0.7 + 0.6 + 0.5) / 3 = 0.6 -> reached.
	// The old rule averaged all four: (0.7 + 0.6 + 0.5 + 0.95) / 4 = 0.6875.
	res := EvaluateConsensus([]*agents.AgentReport{
		rep("market_trend", "bullish", 0.7), rep("news_sentiment", "bullish", 0.6),
		rep("options_chain", "bullish", 0.5), rep("strategy_tester", "neutral", 0.95),
	})
	assert.True(t, res.ConsensusReached)
	assert.Equal(t, "bullish", res.Direction)
	assert.Equal(t, 3, res.AgreeCount)
	assert.InDelta(t, 0.6, res.AvgConfidence, 1e-9)

	// Three agree but their mean is (0.7 + 0.5 + 0.5) / 3 = 0.567 < 0.6 -> not reached,
	// even though a confident non-voter would have lifted the old all-report mean to 0.6625.
	res = EvaluateConsensus([]*agents.AgentReport{
		rep("a", "bearish", 0.7), rep("b", "bearish", 0.5), rep("c", "bearish", 0.5), rep("strategy_tester", "neutral", 0.95),
	})
	assert.False(t, res.ConsensusReached)
	assert.InDelta(t, 0.567, res.AvgConfidence, 1e-9)

	// A tie has no majority direction.
	res = EvaluateConsensus([]*agents.AgentReport{rep("a", "bullish", 0.9), rep("b", "bearish", 0.9)})
	assert.Equal(t, "neutral", res.Direction)
	assert.False(t, res.ConsensusReached)
}

type countingAgent struct {
	name string
	runs atomic.Int32
}

func (c *countingAgent) Name() string { return c.name }
func (c *countingAgent) Run(context.Context) (*agents.AgentReport, error) {
	c.runs.Add(1)
	return rep(c.name, "bullish", 0.7), nil
}

func TestAgentCadenceReusesLastReport(t *testing.T) {
	news := &countingAgent{name: "news_sentiment"}
	trend := &countingAgent{name: "market_trend"}
	mgr := NewResearchManager([]agents.Agent{news, trend}, nil, nil, nil, nil, "")
	mgr.SetAgentIntervals(map[string]time.Duration{"news_sentiment": 30 * time.Minute})
	now := time.Date(2026, 12, 21, 9, 15, 0, 0, time.UTC)
	mgr.SetClock(func() time.Time { return now })
	var observed []string
	var obsMu sync.Mutex
	mgr.SetAgentObserver(func(name string, err error) {
		obsMu.Lock()
		observed = append(observed, name)
		obsMu.Unlock()
	})

	find := func(c ConsensusResult, name string) *agents.AgentReport {
		for _, r := range c.Reports {
			if r.Agent == name {
				return r
			}
		}
		return nil
	}

	c1, err := mgr.RunCycle(context.Background())
	require.NoError(t, err)
	assert.False(t, find(c1, "news_sentiment").Reused)

	now = now.Add(5 * time.Minute)
	c2, err := mgr.RunCycle(context.Background())
	require.NoError(t, err)
	r := find(c2, "news_sentiment")
	require.NotNil(t, r)
	assert.True(t, r.Reused)
	assert.Equal(t, 300.0, r.AgeSeconds)
	assert.False(t, find(c2, "market_trend").Reused)
	assert.EqualValues(t, 1, news.runs.Load(), "a reused report must not run the agent (so nothing is stored)")
	assert.EqualValues(t, 2, trend.runs.Load())

	now = now.Add(25 * time.Minute) // 30 minutes after the fresh run
	c3, err := mgr.RunCycle(context.Background())
	require.NoError(t, err)
	assert.False(t, find(c3, "news_sentiment").Reused)
	assert.EqualValues(t, 2, news.runs.Load())
	// The health monitor hears about fresh runs only: news twice, trend three times.
	obsMu.Lock()
	defer obsMu.Unlock()
	assert.Len(t, observed, 5)
}
