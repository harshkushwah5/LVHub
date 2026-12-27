package main

import (
	"context"
	"os"
	"time"

	"github.com/harshkushwah5/LVHub/internal/decisions"
	"github.com/harshkushwah5/LVHub/internal/storage"
	"github.com/rs/zerolog/log"
)

// decisionsStatus prints whether each pending decision's precondition is met.
func decisionsStatus(ctx context.Context, store *storage.Store, asJSON bool) {
	// Prints and exits: no server, no agents, no price feed, nothing written.
	if _, err := decisions.RunWithShadow(ctx, store, decisions.DefaultApprovalsPath, os.Stdout, asJSON, time.Now()); err != nil {
		log.Fatal().Err(err).Msg("decisions-status failed")
	}
}
