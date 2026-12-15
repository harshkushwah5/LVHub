package learning

import (
	"context"
	"fmt"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// SelfOptimizer orchestrates PatternTracker -> ParamTuner -> ABTester -> Telegram daily at 3:45 PM IST.
type SelfOptimizer struct {
	tracker *PatternTracker
	tuner   *ParamTuner
	tester  *ABTester
	tg      *clients.TelegramClient
	chatID  string
	store   *storage.Store
	log     zerolog.Logger
}

// NewSelfOptimizer constructs a SelfOptimizer.
func NewSelfOptimizer(
	tracker *PatternTracker,
	tuner *ParamTuner,
	tester *ABTester,
	tg *clients.TelegramClient,
	chatID string,
	store *storage.Store,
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

// RunDailyCycle executes the full daily self-learning review and sends a Telegram summary.
func (so *SelfOptimizer) RunDailyCycle(ctx context.Context) error {
	patternsCount := 0
	if so.store != nil {
		results, err := so.store.GetStrategyPerformance(ctx, 20)
		if err == nil {
			for _, r := range results {
				outcome := "loss"
				if r.PnL > 0 {
					outcome = "win"
				}
				_ = so.tracker.RecordTrade(ctx, TradeResult{
					Strategy:  r.StrategyName,
					Symbol:    r.Symbol,
					Timeframe: "5m",
					Outcome:   outcome,
					PnL:       r.PnL,
				})
				patternsCount++

				if active, aErr := so.tuner.GetActiveConfig(ctx, r.StrategyName); aErr == nil && active != nil {
					_ = so.tuner.RecordResult(ctx, r.StrategyName, active.ID, r.PnL > 0, r.PnL)
				}
			}
		}
	}

	topPatterns, _ := so.tracker.GetTopPatterns(ctx, 5)
	topSummary := "none yet"
	if len(topPatterns) > 0 {
		topSummary = fmt.Sprintf("%s (win rate: %.1f%%, %d samples)", topPatterns[0].PatternType, topPatterns[0].WinRate, topPatterns[0].SampleCount)
	}

	paramSummary := "no promotions"
	for _, strat := range []string{"orb", "vwap_bounce", "ma_crossover"} {
		if promoted, _ := so.tuner.EvaluateAndPromote(ctx, strat, 30); promoted != nil {
			paramSummary = fmt.Sprintf("%s promoted config #%d", strat, promoted.ID)
		}
	}

	abSummary := "no tests concluded"
	if so.store != nil {
		running, _ := so.store.GetRunningTests(ctx)
		for _, t := range running {
			if cfg, _ := so.tester.ConcludeTest(ctx, t.ID, "orb"); cfg != nil {
				abSummary = fmt.Sprintf("%s concluded, promoted config #%d", t.TestName, cfg.ID)
			}
		}
	}

	msg := fmt.Sprintf(
		"📊 Daily Learning Report:\n- Patterns analyzed: %d\n- Top pattern: %s\n- Param changes: %s\n- A/B tests: %s",
		patternsCount, topSummary, paramSummary, abSummary,
	)
	if so.tg != nil && so.chatID != "" {
		_ = so.tg.SendMessage(ctx, so.chatID, msg)
	}
	return nil
}

// GetActiveConfig delegates to ParamStore.
func (pt *ParamTuner) GetActiveConfig(ctx context.Context, strategyName string) (*storage.ParamConfig, error) {
	if pt.store == nil {
		return nil, nil
	}
	return pt.store.GetActiveConfig(ctx, strategyName)
}
