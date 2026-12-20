package learning

import (
	"context"
	"fmt"
	"strings"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

// LearningStore is what the daily learning review reads.
type LearningStore interface {
	ClaimClosedPaperPositionsForLearning(ctx context.Context, limit int) ([]storage.PaperPosition, error)
	GetRunningTests(ctx context.Context) ([]storage.ABTest, error)
}

// Sender sends a Telegram message.
type Sender interface {
	SendMessage(ctx context.Context, chatID, text string) error
}

// SelfOptimizer runs the daily learning review at 15:45 IST. It only proposes: it never promotes a
// parameter config or concludes an A/B test by itself. A person applies a proposal.
type SelfOptimizer struct {
	tracker *PatternTracker
	tuner   *ParamTuner
	tester  *ABTester
	tg      Sender
	chatID  string
	store   LearningStore
	log     zerolog.Logger
}

// NewSelfOptimizer constructs a SelfOptimizer.
func NewSelfOptimizer(
	tracker *PatternTracker,
	tuner *ParamTuner,
	tester *ABTester,
	tg Sender,
	chatID string,
	store LearningStore,
	log zerolog.Logger,
) *SelfOptimizer {
	return &SelfOptimizer{
		tracker: tracker,
		tuner:   tuner,
		tester:  tester,
		tg:      tg,
		chatID:  chatID,
		store:   store,
		log:     log,
	}
}

// positionStrategy names the source of a paper position: its metadata "strategy" if set, else its
// "source" (consensus or composer:<id>).
func positionStrategy(p storage.PaperPosition) string {
	for _, k := range []string{"strategy", "source"} {
		if v, ok := p.Metadata[k].(string); ok && v != "" {
			return v
		}
	}
	return "consensus"
}

// DailyReport is what one review found and proposed.
type DailyReport struct {
	PositionsLearned int
	TopPattern       string
	ParamProposals   []string
	ABProposals      []string
}

// Text renders the Telegram message. It always says nothing was applied.
func (r DailyReport) Text() string {
	params := "none"
	if len(r.ParamProposals) > 0 {
		params = strings.Join(r.ParamProposals, "; ")
	}
	ab := "none"
	if len(r.ABProposals) > 0 {
		ab = strings.Join(r.ABProposals, "; ")
	}
	return fmt.Sprintf(
		"📊 Daily Learning Report (proposals only, nothing was applied):\n- Closed paper positions learned: %d\n- Top pattern: %s\n- Param proposals: %s\n- A/B proposals: %s",
		r.PositionsLearned, r.TopPattern, params, ab,
	)
}

// RunDailyCycle feeds newly closed paper positions (each once) to the pattern and parameter
// statistics, works out what it would promote or conclude, and sends that as a proposal.
func (so *SelfOptimizer) RunDailyCycle(ctx context.Context) error {
	rep := so.Review(ctx)
	if so.tg != nil && so.chatID != "" {
		if err := so.tg.SendMessage(ctx, so.chatID, rep.Text()); err != nil {
			so.log.Warn().Err(err).Msg("telegram send failed")
		}
	}
	return nil
}

// Review does the work of RunDailyCycle without sending anything.
func (so *SelfOptimizer) Review(ctx context.Context) DailyReport {
	var rep DailyReport
	if so.store != nil {
		positions, err := so.store.ClaimClosedPaperPositionsForLearning(ctx, 500)
		if err != nil {
			so.log.Warn().Err(err).Msg("learning: reading closed paper positions failed")
		}
		for _, p := range positions {
			strat := positionStrategy(p)
			outcome := "loss"
			if p.RealizedPnL > 0 {
				outcome = "win"
			}
			if so.tracker != nil {
				if err := so.tracker.RecordTrade(ctx, TradeResult{Strategy: strat, Symbol: p.Symbol, Timeframe: "5m", Outcome: outcome, PnL: p.RealizedPnL}); err != nil {
					so.log.Warn().Err(err).Msg("record trade failed")
				}
			}
			if so.tuner != nil {
				if active, aErr := so.tuner.GetActiveConfig(ctx, strat); aErr == nil && active != nil {
					if err := so.tuner.RecordResult(ctx, strat, active.ID, p.RealizedPnL > 0, p.RealizedPnL); err != nil {
						so.log.Warn().Err(err).Msg("record result failed")
					}
				}
			}
			rep.PositionsLearned++
		}
	}

	rep.TopPattern = "none yet"
	if so.tracker != nil {
		top, topErr := so.tracker.GetTopPatterns(ctx, 5)
		if topErr != nil {
			so.log.Warn().Err(topErr).Msg("get top patterns failed")
		}
		if len(top) > 0 {
			rep.TopPattern = fmt.Sprintf("%s (win rate: %.1f%%, %d samples)", top[0].PatternType, top[0].WinRate, top[0].SampleCount)
		}
	}

	if so.tuner != nil {
		for _, strat := range []string{"orb", "vwap_bounce", "ma_crossover"} {
			best, bestErr := so.tuner.ProposePromotion(ctx, strat, 30)
			if bestErr != nil {
				so.log.Warn().Err(bestErr).Str("strategy", strat).Msg("propose promotion failed")
			}
			if best != nil {
				rep.ParamProposals = append(rep.ParamProposals, fmt.Sprintf("%s: promote config #%d", strat, best.ID))
			}
		}
	}

	if so.store != nil && so.tester != nil {
		running, runningErr := so.store.GetRunningTests(ctx)
		if runningErr != nil {
			so.log.Warn().Err(runningErr).Msg("get running tests failed")
		}
		for _, t := range running {
			what, whatErr := so.tester.ProposeConclusion(ctx, t.ID)
			if whatErr != nil {
				so.log.Warn().Err(whatErr).Int("test_id", t.ID).Msg("propose conclusion failed")
			}
			if what != "" {
				rep.ABProposals = append(rep.ABProposals, fmt.Sprintf("%s: %s", t.TestName, what))
			}
		}
	}
	return rep
}

// GetActiveConfig delegates to ParamStore.
func (pt *ParamTuner) GetActiveConfig(ctx context.Context, strategyName string) (*storage.ParamConfig, error) {
	if pt.store == nil {
		return nil, nil
	}
	return pt.store.GetActiveConfig(ctx, strategyName)
}
