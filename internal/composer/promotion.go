package composer

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/audit"
)

// Promoter reviews active virtual strategies daily and retires underperformers or recommends winners.
type Promoter struct {
	composer        *Composer
	store           Storer
	minSamples      int
	maxActive       int
	minEdgePct      float64
	pValueThreshold float64
	audit           *audit.Logger
	log             zerolog.Logger
}

// AttachAudit records every status change the promoter makes in the audit log.
func (p *Promoter) AttachAudit(al *audit.Logger) { p.audit = al }

func (p *Promoter) record(ctx context.Context, action string, strategyID int, reason string) {
	p.audit.Record(ctx, action, "composer:promoter", fmt.Sprintf("strategy_id=%d", strategyID),
		map[string]interface{}{"reason": reason}, "ok")
}

// NewPromoter constructs a Promoter with default Day 4 thresholds (50 trades, 10 max active, 5% edge, p < 0.05).
func NewPromoter(c *Composer, store Storer, log zerolog.Logger) *Promoter {
	return &Promoter{
		composer:        c,
		store:           store,
		log:             log,
		minSamples:      50,
		maxActive:       10,
		minEdgePct:      0.05,
		pValueThreshold: 0.05,
	}
}

// Configure overrides default promotion/retirement thresholds.
func (p *Promoter) Configure(minSamples, maxActive int, minEdgePct, pValueThreshold float64) {
	if minSamples > 0 {
		p.minSamples = minSamples
	}
	if maxActive > 0 {
		p.maxActive = maxActive
	}
	if minEdgePct > 0 {
		p.minEdgePct = minEdgePct
	}
	if pValueThreshold > 0 {
		p.pValueThreshold = pValueThreshold
	}
}

// Review computes 30-day performance for active strategies and retires or marks recommend_live.
func (p *Promoter) Review(ctx context.Context) error {
	strategies, err := p.store.GetActiveStrategies(ctx)
	if err != nil {
		return err
	}

	end := time.Now().UTC()
	start := end.AddDate(0, 0, -30)

	for _, strat := range strategies {
		perf, err := p.store.ComputeAndStorePerformance(ctx, strat.ID, start, end)
		if err != nil {
			p.log.Error().Err(err).Int("strategy_id", strat.ID).Msg("perf compute failed")
			continue
		}

		if perf.PaperTrades < p.minSamples {
			continue
		}

		// The edge and p-value thresholds are heuristics, not a validated edge.
		if perf.BaselineDelta < -p.minEdgePct {
			reason := fmt.Sprintf("underperforms baseline by %.1f%% over 30d", perf.BaselineDelta*100)
			if err := p.store.UpdateStrategyStatus(ctx, strat.ID, "retired", reason); err == nil {
				p.record(ctx, "composer_retired", strat.ID, reason)
			}
			p.log.Info().Int("strategy_id", strat.ID).Msg("strategy retired")
			continue
		}

		if perf.BaselineDelta > p.minEdgePct && perf.PValue < p.pValueThreshold {
			reason := fmt.Sprintf("edge %.1f%% p=%.3f over %d trades", perf.BaselineDelta*100, perf.PValue, perf.PaperTrades)
			if err := p.store.UpdateStrategyStatus(ctx, strat.ID, "recommend_live", reason); err == nil {
				p.record(ctx, "composer_recommend_live", strat.ID, reason)
			}
		}
	}
	return nil
}

// PromoteToLive promotes a recommend_live strategy to live. Human-only: it is called from the admin
// API and the Telegram /promote command, which write the audit entry with the person's identity.
func (p *Promoter) PromoteToLive(ctx context.Context, strategyID int) error {
	strat, err := p.store.GetStrategyByID(ctx, strategyID)
	if err != nil {
		return err
	}
	if strat == nil {
		return fmt.Errorf("strategy %d not found", strategyID)
	}
	if strat.Status != "recommend_live" {
		return fmt.Errorf("strategy %d not in recommend_live status", strategyID)
	}
	actives, _ := p.store.GetActiveStrategies(ctx)
	if len(actives) > p.maxActive {
		return fmt.Errorf("cap reached: %d active strategies", len(actives))
	}
	return p.store.UpdateStrategyStatus(ctx, strategyID, "live", "")
}

// pValueTwoProp computes a two-sided two-proportion z-test p-value (NIST Engineering Statistics Handbook).
func pValueTwoProp(w1, n1, w2, n2 int) float64 {
	if n1 <= 0 || n2 <= 0 {
		return 1.0
	}
	p1 := float64(w1) / float64(n1)
	p2 := float64(w2) / float64(n2)
	pPool := float64(w1+w2) / float64(n1+n2)
	if pPool <= 0 || pPool >= 1 {
		return 1.0
	}
	se := math.Sqrt(pPool * (1.0 - pPool) * (1.0/float64(n1) + 1.0/float64(n2)))
	if se == 0 {
		return 1.0
	}
	z := math.Abs(p1-p2) / se
	return math.Erfc(z / math.Sqrt2)
}
