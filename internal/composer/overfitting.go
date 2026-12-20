package composer

import (
	"context"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

// OverfitDetector compares train vs recent win rates and demotes overfit live strategies.
type OverfitDetector struct {
	store               AutoStorer
	log                 zerolog.Logger
	divergenceThreshold float64 // default 0.20 (20pp)
	minTrades           int     // default 60
}

// NewOverfitDetector constructs an OverfitDetector.
func NewOverfitDetector(store AutoStorer, divergenceThreshold float64, minTrades int, log zerolog.Logger) *OverfitDetector {
	if divergenceThreshold <= 0 {
		divergenceThreshold = 0.20
	}
	if minTrades <= 0 {
		minTrades = 60
	}
	return &OverfitDetector{
		store:               store,
		divergenceThreshold: divergenceThreshold,
		minTrades:           minTrades,
		log:                 log,
	}
}

// Scan checks active strategies with >= minTrades for >= 20pp win-rate drop.
func (o *OverfitDetector) Scan(ctx context.Context) error {
	strategies, err := o.store.GetActiveStrategies(ctx)
	if err != nil {
		return err
	}
	for _, strat := range strategies {
		trades, err := o.store.GetTradesByStrategy(ctx, strat.ID, o.minTrades)
		if err != nil || len(trades) < o.minTrades {
			continue
		}
		split := (len(trades) * 2) / 3
		trainWR := tradeWinRate(trades[:split])
		recentWR := tradeWinRate(trades[split:])
		divergence := trainWR - recentWR

		if divergence >= o.divergenceThreshold {
			action := "flagged"
			if strat.Status == "live" {
				if err := o.store.UpdateStrategyStatus(ctx, strat.ID, "paper", "overfitting detected: demoted from live"); err != nil {
					o.log.Warn().Err(err).Msg("update strategy status failed")
				}
				action = "demoted"
			}
			if err := o.store.LogOverfitAlert(ctx, strat.ID, trainWR, recentWR, divergence, action); err != nil {
				o.log.Warn().Err(err).Msg("log overfit alert failed")
			}
			o.log.Warn().Int("strategy_id", strat.ID).
				Float64("train_wr", trainWR).Float64("recent_wr", recentWR).
				Str("action", action).
				Msg("overfitting detected")
		}
	}
	return nil
}

func tradeWinRate(trades []storage.StrategyTradeOutcome) float64 {
	if len(trades) == 0 {
		return 0
	}
	wins := 0
	for _, t := range trades {
		if t.PnL > 0 {
			wins++
		}
	}
	return float64(wins) / float64(len(trades))
}
