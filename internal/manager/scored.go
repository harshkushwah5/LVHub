package manager

import (
	"context"
	"math"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/harshkushwah5/LVHub/internal/agents"
	"github.com/harshkushwah5/LVHub/internal/scorecard"
	"github.com/harshkushwah5/LVHub/internal/storage"
	"github.com/harshkushwah5/LVHub/internal/timeframe"
)

// Consensus modes.
const (
	ConsensusModeEqual  = "equal"
	ConsensusModeScored = "scored"
)

// ScoredAgents are the agents a scored consensus weighs, with their current logic version.
var ScoredAgents = map[string]string{
	"market_trend":   agents.MarketTrendVersion,
	"news_sentiment": agents.NewsSentimentVersion,
	"options_chain":  agents.OptionsChainVersion,
	"mtf":            timeframe.MTFVersion,
}

// WeightsFromScorecard gives each agent the Wilson lower bound of its 30-minute NIFTY hit rate
// minus 0.50, but only when its verdict for its current agent_version is "skill"; otherwise 0.
// Lines for an older version never count: a logic change starts the agent from zero.
func WeightsFromScorecard(lines []scorecard.Line) map[string]float64 {
	w := map[string]float64{}
	for agent := range ScoredAgents {
		w[agent] = 0
	}
	for _, l := range lines {
		version, ok := ScoredAgents[l.Agent]
		if !ok || l.AgentVersion != version || l.Symbol != "NIFTY" || l.Horizon != scorecard.Horizon30m {
			continue
		}
		if l.Verdict == scorecard.VerdictSkill && l.WilsonLow > 0.5 {
			w[l.Agent] = l.WilsonLow - 0.5
		}
	}
	return w
}

// ScoredDecision is one cycle's score-weighted consensus.
type ScoredDecision struct {
	Score      float64            `json:"score"`
	Direction  string             `json:"direction"`
	Reached    bool               `json:"reached"`
	Agree      int                `json:"agree"`
	Disagree   int                `json:"disagree"`
	Weights    map[string]float64 `json:"weights"`
	Directions map[string]string  `json:"directions"`
}

func dirSign(d string) float64 {
	switch d {
	case "bullish":
		return 1
	case "bearish":
		return -1
	}
	return 0
}

// ScoreConsensus computes S = sum of weight x direction (+1 bullish, -1 bearish, 0 neutral). The
// direction is the sign of S. It is reached when at least two agents with positive weight agree
// with it and no agent with positive weight disagrees. All-zero weights never reach a decision.
func ScoreConsensus(directions map[string]string, weights map[string]float64) ScoredDecision {
	d := ScoredDecision{Direction: "neutral", Weights: weights, Directions: directions}
	for agent, dir := range directions {
		d.Score += weights[agent] * dirSign(dir)
	}
	d.Score = math.Round(d.Score*1e6) / 1e6
	switch {
	case d.Score > 0:
		d.Direction = "bullish"
	case d.Score < 0:
		d.Direction = "bearish"
	default:
		return d
	}
	want := dirSign(d.Direction)
	for agent, dir := range directions {
		if weights[agent] <= 0 {
			continue
		}
		switch dirSign(dir) {
		case want:
			d.Agree++
		case -want:
			d.Disagree++
		}
	}
	d.Reached = d.Agree >= 2 && d.Disagree == 0
	return d
}

// cycleDirections collects each scored agent's current NIFTY direction: the cycle's reports
// (fresh or reused, since a reused report is still the agent's current view) and the MTF result.
func cycleDirections(reports []*agents.AgentReport, mtf *timeframe.MTFResult) map[string]string {
	out := map[string]string{}
	for _, r := range reports {
		if r == nil {
			continue
		}
		if _, ok := ScoredAgents[r.Agent]; !ok {
			continue
		}
		dir := firstDirection(r)
		if r.Agent == "options_chain" {
			if an, ok := r.Data["analyses"].(map[string]agents.OptionsAnalysis); ok {
				if a, ok := an["NIFTY"]; ok {
					dir = a.Direction
				}
			}
		}
		out[r.Agent] = dir
	}
	if mtf != nil {
		out["mtf"] = mtf.Direction
	}
	return out
}

// weightSource caches agent weights from the scorecard, refreshed at most every refreshEvery.
type weightSource struct {
	mu           sync.Mutex
	store        scorecard.Store
	days         int
	refreshEvery time.Duration
	at           time.Time
	weights      map[string]float64
}

func (ws *weightSource) get(ctx context.Context, now time.Time) map[string]float64 {
	ws.mu.Lock()
	defer ws.mu.Unlock()
	if ws.weights != nil && now.Sub(ws.at) < ws.refreshEvery {
		return ws.weights
	}
	lines, err := scorecard.Load(ctx, ws.store, ws.days, now)
	if err != nil {
		log.Warn().Err(err).Msg("scored consensus: reading the scorecard failed; weights stay as they were")
		if ws.weights == nil {
			return WeightsFromScorecard(nil)
		}
		return ws.weights
	}
	ws.weights, ws.at = WeightsFromScorecard(lines), now
	return ws.weights
}

// scoredRow is the ledger row for a reached scored decision.
func scoredRow(cycleAt time.Time, d ScoredDecision, fresh []*agents.AgentReport) storage.AgentPrediction {
	cycleAt = cycleAt.UTC().Truncate(time.Second)
	var spot *float64
	if v, ok := cycleSpots(fresh)["NIFTY"]; ok {
		spot = fptr(v)
	}
	return storage.AgentPrediction{CycleAt: cycleAt, Agent: "consensus_scored", AgentVersion: ConsensusVersion,
		Symbol: "NIFTY", Direction: d.Direction, Confidence: fptr(math.Abs(d.Score)), Spot: spot,
		Details: map[string]any{"score": d.Score, "weights": d.Weights, "directions": d.Directions, "agree": d.Agree}}
}

// asConsensus turns a scored decision into the live consensus (scored mode only).
func (d ScoredDecision) asConsensus(base ConsensusResult) ConsensusResult {
	base.Direction = d.Direction
	base.ConsensusReached = d.Reached
	base.AgreeCount = d.Agree
	base.AvgConfidence = math.Round(math.Abs(d.Score)*1000) / 1000
	return base
}
