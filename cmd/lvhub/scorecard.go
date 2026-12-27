package main

import (
	"context"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/harshkushwah5/LVHub/internal/scorecard"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// printScorecard prints the agent scorecard table for the last days of predictions.
func printScorecard(ctx context.Context, store *storage.Store, days int) {
	// Prints the table and exits: no server, no agents.
	if days <= 0 {
		days = 30
	}
	now := time.Now()
	since := now.AddDate(0, 0, -days)
	preds, err := store.AgentPredictionsSince(ctx, since)
	if err != nil {
		log.Fatal().Err(err).Msg("scorecard query failed")
	}
	fmt.Print(scorecard.FormatTable(scorecard.Build(preds), days))
	skips, skipErr := store.ShadowSkipCountsSince(ctx, scorecard.AgentVolatilityShadow, since)
	if skipErr != nil {
		log.Warn().Err(skipErr).Msg("volatility shadow skip counts query failed")
	}
	fmt.Print(scorecard.FormatVolatilityTable(scorecard.SummariseVolatility(preds), skips))
	dayTypes, dtErr := store.SessionDayTypes(ctx)
	if dtErr != nil {
		log.Warn().Err(dtErr).Msg("session day types query failed")
	}
	fmt.Print(scorecard.FormatDayTypeBreakdown(scorecard.BreakdownByDayType(preds, dayTypes)))
}
