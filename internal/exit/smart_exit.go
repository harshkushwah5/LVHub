package exit

import (
	"context"
	"math"
	"time"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/eventbus"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// OpenPosition tracks an active trade evaluated on each price tick.
type OpenPosition struct {
	Symbol            string
	Qty               int
	EntryPrice        float64
	CurrentPrice      float64
	StopLoss          float64
	TargetPrice       float64
	IsOption          bool
	EntryIV           float64
	CurrentIV         float64
	EntryDelta        float64
	CurrentDelta      float64
	TimeToExpiry      time.Duration
	CorrelationBroken bool
	PartialExited     bool
}

// ExitDecision is the output of SmartExit.Evaluate.
type ExitDecision struct {
	Action      string  `json:"action"` // hold, exit_full, exit_partial, tighten_sl
	ExitQty     int     `json:"exit_qty"`
	NewStopLoss float64 `json:"new_stop_loss"`
	Reason      string  `json:"reason"`
}

// SmartExit evaluates trailing stops, IV crush, time decay, partial exits, delta drift, and correlation breaks.
type SmartExit struct {
	angel *clients.AngelClient
	store *storage.Store
	bus   *eventbus.EventBus
	log   zerolog.Logger
}

// New constructs a SmartExit engine.
func New(angel *clients.AngelClient, store *storage.Store, bus *eventbus.EventBus, log zerolog.Logger) *SmartExit {
	return &SmartExit{angel: angel, store: store, bus: bus, log: log}
}

// Evaluate applies smart exit rules to an open position.
func (se *SmartExit) Evaluate(ctx context.Context, pos OpenPosition) ExitDecision {
	targetDist := pos.TargetPrice - pos.EntryPrice
	profit := pos.CurrentPrice - pos.EntryPrice

	// 1. IV crush exit (> 15% IV drop since entry)
	if pos.IsOption && pos.EntryIV > 0 && ((pos.EntryIV-pos.CurrentIV)/pos.EntryIV)*100.0 > 15.0 {
		return ExitDecision{Action: "exit_full", ExitQty: pos.Qty, Reason: "IV crush > 15% since entry"}
	}

	// 2. Time decay exit (TTE < 1h and profit < 0.5x target)
	if pos.IsOption && pos.TimeToExpiry > 0 && pos.TimeToExpiry < time.Hour && targetDist > 0 && profit < 0.5*targetDist {
		return ExitDecision{Action: "exit_full", ExitQty: pos.Qty, Reason: "TTE < 1 hour with insufficient profit"}
	}

	// 3. Partial exit at 1x target (50% qty)
	if targetDist > 0 && profit >= targetDist && !pos.PartialExited && pos.Qty >= 2 {
		half := pos.Qty / 2
		newSL := math.Round((pos.EntryPrice+0.5*profit)*100) / 100
		return ExitDecision{Action: "exit_partial", ExitQty: half, NewStopLoss: newSL, Reason: "1x target hit: partial exit 50% and trail remainder"}
	}

	// 4. Trailing stop tightening
	if targetDist > 0 && profit >= targetDist {
		trailSL := math.Round((pos.EntryPrice+0.5*profit)*100) / 100
		if trailSL > pos.StopLoss {
			return ExitDecision{Action: "tighten_sl", NewStopLoss: trailSL, Reason: "profit >= 1x target: trail SL at 50% unrealized profit"}
		}
	} else if targetDist > 0 && profit >= 0.5*targetDist && pos.StopLoss < pos.EntryPrice {
		return ExitDecision{Action: "tighten_sl", NewStopLoss: pos.EntryPrice, Reason: "profit > 0.5x target: move SL to breakeven"}
	}

	// 5. Correlation break tightening
	if pos.CorrelationBroken {
		midSL := math.Round(((pos.StopLoss+pos.CurrentPrice)/2.0)*100) / 100
		return ExitDecision{Action: "tighten_sl", NewStopLoss: midSL, Reason: "NIFTY-BankNIFTY correlation break detected"}
	}

	// 6. Delta drift review (> 50% drift from entry delta)
	if pos.IsOption && pos.EntryDelta != 0 && math.Abs(pos.CurrentDelta-pos.EntryDelta)/math.Abs(pos.EntryDelta) > 0.50 {
		return ExitDecision{Action: "tighten_sl", NewStopLoss: math.Max(pos.StopLoss, pos.EntryPrice), Reason: "option delta drifted > 50%"}
	}

	return ExitDecision{Action: "hold", NewStopLoss: pos.StopLoss, Reason: "hold position"}
}

// StartTickListener subscribes to EventPriceTick on the bus until ctx is cancelled.
func (se *SmartExit) StartTickListener(ctx context.Context, bus *eventbus.EventBus) {
	if bus == nil {
		return
	}
	ch := bus.Subscribe(eventbus.EventPriceTick, 100)
	defer bus.Unsubscribe(eventbus.EventPriceTick, ch)
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-ch:
			if !ok {
				return
			}
		}
	}
}
