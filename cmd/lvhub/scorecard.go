package main

import (
	"context"
	"fmt"
	"time"

	"github.com/harshkushwah5/LVHub/internal/scorecard"
	"github.com/harshkushwah5/LVHub/internal/storage"
	"github.com/rs/zerolog/log"
)

// printScorecard prints the agent scorecard table for the last days of predictions.
func printScorecard(ctx context.Context, store *storage.Store, days int) {
	// Prints the table and exits: no server, no agents.
	lines, err := scorecard.Load(ctx, store, days, time.Now())
	if err != nil {
		log.Fatal().Err(err).Msg("scorecard query failed")
	}
	fmt.Print(scorecard.FormatTable(lines, days))
}
