package composer

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

// Storer abstracts storage operations required by StateBuilder, Composer, and Promoter.
type Storer interface {
	GetLatestReports(ctx context.Context, limit int) ([]storage.ResearchReportRow, error)
	GetLatestMTF(ctx context.Context, symbol string) (*storage.MTFAnalysis, error)
	GetPCRHistory(ctx context.Context, symbol string, limit int) ([]float64, error)
	GetLatestBreadth(ctx context.Context) (*storage.MarketBreadth, error)
	GetCorrelations(ctx context.Context) ([]storage.CorrelationData, error)

	InsertGeneratedStrategy(ctx context.Context, name, desc string, spec []byte, parentID *int, createdBy string) (int, error)
	UpdateStrategyStatus(ctx context.Context, id int, status, reason string) error
	GetActiveStrategies(ctx context.Context) ([]storage.GeneratedStrategy, error)
	ListStrategies(ctx context.Context, status string) ([]storage.GeneratedStrategy, error)
	GetStrategyByID(ctx context.Context, id int) (*storage.GeneratedStrategy, error)
	GetStrategyByName(ctx context.Context, name string) (*storage.GeneratedStrategy, error)

	RecordEvaluation(ctx context.Context, strategyID int, symbol string, state []byte, fired bool, direction string, confidence float64) error
	GetRecentEvaluations(ctx context.Context, strategyID int, limit int) ([]storage.StrategyEvaluation, error)

	ComputeAndStorePerformance(ctx context.Context, strategyID int, periodStart, periodEnd time.Time) (*storage.StrategyPerformance, error)
	GetStrategyLeaderboard(ctx context.Context, since time.Time, minTrades int) ([]storage.StrategyPerformance, error)
}

// MarketState holds a point-in-time snapshot of all primitive indicator values for a symbol.
type MarketState struct {
	Symbol    string                 `json:"symbol"`
	Timestamp time.Time              `json:"timestamp"`
	Values    map[string]interface{} `json:"values"`
}

// StateBuilder builds MarketState from DB queries and live references.
type StateBuilder struct {
	store Storer
}

// NewStateBuilder constructs a StateBuilder.
func NewStateBuilder(store Storer) *StateBuilder {
	return &StateBuilder{store: store}
}

// BuildFor populates a MarketState snapshot for symbol.
func (b *StateBuilder) BuildFor(ctx context.Context, symbol string) (MarketState, error) {
	now := time.Now().UTC()
	state := MarketState{
		Symbol:    symbol,
		Timestamp: now,
		Values:    make(map[string]interface{}),
	}

	state.Values["session"] = classifyISTSession(now)

	if b.store == nil {
		return state, nil
	}

	if mtf, err := b.store.GetLatestMTF(ctx, symbol); err == nil && mtf != nil {
		state.Values["mtf_confluence"] = mtf.ConfluenceScore
		state.Values["mtf_direction"] = strings.ToLower(mtf.Direction)
	}

	if pcrHist, err := b.store.GetPCRHistory(ctx, symbol, 1); err == nil && len(pcrHist) > 0 {
		state.Values["pcr_oi"] = pcrHist[0]
	}

	if breadth, err := b.store.GetLatestBreadth(ctx); err == nil && breadth != nil {
		if breadth.Declines > 0 {
			state.Values["market_breadth_ratio"] = float64(breadth.Advances) / float64(breadth.Declines)
			state.Values["breadth_thrust"] = breadth.Advances > 2*breadth.Declines && breadth.AdvanceVolume > breadth.DeclineVolume
		}
	}

	if corrs, err := b.store.GetCorrelations(ctx); err == nil {
		for _, c := range corrs {
			if strings.Contains(strings.ToUpper(c.Pair), "NIFTY") && strings.Contains(strings.ToUpper(c.Pair), "BANKNIFTY") {
				state.Values["nifty_banknifty_corr"] = c.Correlation
				break
			}
		}
	}

	if reports, err := b.store.GetLatestReports(ctx, 20); err == nil {
		for _, r := range reports {
			switch r.AgentName {
			case "market_trend":
				if dir, ok := r.Data["direction"].(string); ok {
					state.Values["trend_direction"] = strings.ToLower(dir)
				}
				if vr, ok := r.Data["vix_regime"].(string); ok {
					state.Values["vix_regime"] = strings.ToLower(vr)
				}
				if vv, ok := toFloatOK(r.Data["vix"]); ok {
					state.Values["vix_value"] = vv
				}
			case "news_sentiment":
				if sc, ok := toFloatOK(r.Data["score"]); ok {
					state.Values["sentiment_score"] = sc
				}
			case "options_chain":
				if symData, ok := r.Data[symbol].(map[string]interface{}); ok {
					if v, ok := toFloatOK(symData["oi_pcr"]); ok {
						state.Values["pcr_oi"] = v
					}
					if v, ok := toFloatOK(symData["volume_pcr"]); ok {
						state.Values["pcr_volume"] = v
					}
					if v, ok := toFloatOK(symData["iv_percentile"]); ok {
						state.Values["iv_percentile"] = v
					}
					if bu, ok := symData["buildup"].(string); ok {
						state.Values["options_oi_buildup"] = bu
					}
					spot, okS := toFloatOK(symData["spot"])
					mp, okM := toFloatOK(symData["max_pain"])
					if okS && okM && spot > 0 {
						diffPct := math.Abs(mp-spot) / spot
						if diffPct < 0.003 {
							state.Values["max_pain_vs_spot"] = "near"
						} else if mp > spot {
							state.Values["max_pain_vs_spot"] = "above"
						} else {
							state.Values["max_pain_vs_spot"] = "below"
						}
					}
				}
			}
		}
	}

	return state, nil
}

func classifyISTSession(t time.Time) string {
	ist, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		ist = time.FixedZone("IST", 5*3600+30*60)
	}
	loc := t.In(ist)
	mins := loc.Hour()*60 + loc.Minute()
	switch {
	case mins < 9*60+45:
		return "opening"
	case mins < 11*60+30:
		return "morning"
	case mins < 13*60+30:
		return "midday"
	case mins < 14*60+45:
		return "afternoon"
	default:
		return "closing"
	}
}

func toFloatOK(v interface{}) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	default:
		return 0, false
	}
}
