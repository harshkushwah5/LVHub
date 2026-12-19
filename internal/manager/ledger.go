package manager

import (
	"time"

	"github.com/harshkushwah5/LVHub/internal/agents"
	"github.com/harshkushwah5/LVHub/internal/ops"
	"github.com/harshkushwah5/LVHub/internal/storage"
	"github.com/harshkushwah5/LVHub/internal/timeframe"
)

// ConsensusVersion is recorded with every consensus prediction; bump it whenever the consensus rule changes.
const ConsensusVersion = "2026-12-20"

func fptr(v float64) *float64 { return &v }

// cycleSpots returns the cycle's live spot per index, from this cycle's fresh reports only:
// NIFTY from market_trend, else options_chain; BANKNIFTY from options_chain, else market_trend.
// A symbol with no live spot is left out (its rows store spot NULL and stay unscored).
func cycleSpots(fresh []*agents.AgentReport) map[string]float64 {
	var mtNifty, mtBank, ocNifty, ocBank float64
	for _, r := range fresh {
		if r == nil || r.Data == nil || r.Reused {
			continue
		}
		switch r.Agent {
		case "market_trend":
			if v, ok := r.Data["nifty_ltp"].(float64); ok && v > 0 {
				mtNifty = v
			}
			if v, ok := r.Data["banknifty_ltp"].(float64); ok && v > 0 {
				mtBank = v
			}
		case "options_chain":
			if an, ok := r.Data["analyses"].(map[string]agents.OptionsAnalysis); ok {
				if a, ok := an["NIFTY"]; ok && a.Spot > 0 {
					ocNifty = a.Spot
				}
				if a, ok := an["BANKNIFTY"]; ok && a.Spot > 0 {
					ocBank = a.Spot
				}
			}
		}
	}
	out := map[string]float64{}
	if mtNifty > 0 {
		out["NIFTY"] = mtNifty
	} else if ocNifty > 0 {
		out["NIFTY"] = ocNifty
	}
	if ocBank > 0 {
		out["BANKNIFTY"] = ocBank
	} else if mtBank > 0 {
		out["BANKNIFTY"] = mtBank
	}
	return out
}

func firstDirection(r *agents.AgentReport) string {
	if r == nil || len(r.Signals) == 0 {
		return "neutral"
	}
	return r.Signals[0].Direction
}

// buildCycleRows makes the cycle's scorecard rows: one per fresh report of market_trend,
// news_sentiment and options_chain (NIFTY, and BANKNIFTY for options_chain), one for mtf, and one for
// consensus when it was reached. Neutral predictions are stored too. Reused reports add nothing.
func buildCycleRows(cycleAt time.Time, fresh []*agents.AgentReport, mtf *timeframe.MTFResult, cons ConsensusResult) []storage.AgentPrediction {
	cycleAt = cycleAt.UTC().Truncate(time.Second)
	spots := cycleSpots(fresh)
	spotFor := func(sym string) *float64 {
		if v, ok := spots[sym]; ok {
			return fptr(v)
		}
		return nil
	}
	row := func(agent, version, sym, dir string, conf float64, details map[string]any) storage.AgentPrediction {
		if dir != "bullish" && dir != "bearish" {
			dir = "neutral"
		}
		return storage.AgentPrediction{CycleAt: cycleAt, Agent: agent, AgentVersion: version, Build: ops.Version,
			Symbol: sym, Direction: dir, Confidence: fptr(conf), Spot: spotFor(sym), Details: details}
	}
	var rows []storage.AgentPrediction
	for _, r := range fresh {
		if r == nil || r.Reused {
			continue
		}
		switch r.Agent {
		case "market_trend":
			rows = append(rows, row(r.Agent, agents.MarketTrendVersion, "NIFTY", firstDirection(r), r.Confidence,
				map[string]any{"report_type": r.ReportType}))
		case "news_sentiment":
			rows = append(rows, row(r.Agent, agents.NewsSentimentVersion, "NIFTY", firstDirection(r), r.Confidence,
				map[string]any{"report_type": r.ReportType}))
		case "options_chain":
			an, _ := r.Data["analyses"].(map[string]agents.OptionsAnalysis)
			for _, sym := range []string{"NIFTY", "BANKNIFTY"} {
				a, ok := an[sym]
				if !ok {
					continue
				}
				rows = append(rows, row(r.Agent, agents.OptionsChainVersion, sym, a.Direction, a.Confidence,
					map[string]any{"score": a.Score, "buildup": a.Buildup, "analysis_spot": a.Spot}))
			}
		}
	}
	if mtf != nil {
		rows = append(rows, row("mtf", timeframe.MTFVersion, "NIFTY", mtf.Direction, mtf.Confluence,
			map[string]any{"confluence": mtf.Confluence}))
	}
	if cons.ConsensusReached {
		rows = append(rows, row("consensus", ConsensusVersion, "NIFTY", cons.Direction, cons.AvgConfidence,
			map[string]any{"agree_count": cons.AgreeCount}))
	}
	return rows
}
