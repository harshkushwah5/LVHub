package exit

import (
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
)

func TestSmartExitDecisions(t *testing.T) {
	se := New(nil, nil, nil, zerolog.Nop())
	ctx := context.Background()

	// IV crush > 15%
	ivCrush := se.Evaluate(ctx, OpenPosition{
		Qty: 50, EntryPrice: 100, CurrentPrice: 105, TargetPrice: 140, StopLoss: 80,
		IsOption: true, EntryIV: 20, CurrentIV: 16, TimeToExpiry: 5 * time.Hour,
	})
	assert.Equal(t, "exit_full", ivCrush.Action)

	// Time decay < 1h and profit < 0.5x target
	tteExit := se.Evaluate(ctx, OpenPosition{
		Qty: 50, EntryPrice: 100, CurrentPrice: 105, TargetPrice: 140, StopLoss: 80,
		IsOption: true, TimeToExpiry: 30 * time.Minute,
	})
	assert.Equal(t, "exit_full", tteExit.Action)

	// Partial exit at 1x target
	partial := se.Evaluate(ctx, OpenPosition{
		Qty: 50, EntryPrice: 100, CurrentPrice: 145, TargetPrice: 140, StopLoss: 80,
	})
	assert.Equal(t, "exit_partial", partial.Action)
	assert.Equal(t, 25, partial.ExitQty)

	// Trail SL to breakeven at > 0.5x target
	trailBE := se.Evaluate(ctx, OpenPosition{
		Qty: 50, EntryPrice: 100, CurrentPrice: 125, TargetPrice: 140, StopLoss: 80,
	})
	assert.Equal(t, "tighten_sl", trailBE.Action)
	assert.Equal(t, 100.0, trailBE.NewStopLoss)
}
