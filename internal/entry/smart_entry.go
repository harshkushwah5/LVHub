package entry

import (
	"context"
	"fmt"
	"math"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/eventbus"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// EntryCandidate describes the market state at the moment an entry signal is checked.
type EntryCandidate struct {
	Symbol        string
	Direction     string // bullish/long or bearish/short
	LTP           float64
	VWAP          float64
	BarVolume     int64
	AvgVolume20   float64
	Bid           float64
	Ask           float64
	IsOption      bool
	Delta         float64
	MTFConfluence float64
}

// EntryCheck is the validation output from SmartEntry.
type EntryCheck struct {
	Passed         bool    `json:"passed"`
	Reason         string  `json:"reason"`
	SuggestedPrice float64 `json:"suggested_price"`
	Confidence     float64 `json:"confidence"`
}

// SmartEntry validates VWAP pullback, volume, spread, option delta, and MTF confluence.
type SmartEntry struct {
	angel *clients.AngelClient
	store *storage.Store
	bus   *eventbus.EventBus
	log   zerolog.Logger
}

// New constructs a SmartEntry engine.
func New(angel *clients.AngelClient, store *storage.Store, bus *eventbus.EventBus, log zerolog.Logger) *SmartEntry {
	return &SmartEntry{angel: angel, store: store, bus: bus, log: log}
}

// Check runs all 5 smart-entry filters on cand.
func (se *SmartEntry) Check(ctx context.Context, cand EntryCandidate) EntryCheck {
	if cand.LTP <= 0 {
		return EntryCheck{Passed: false, Reason: "invalid LTP"}
	}

	// 1. VWAP pullback (within 0.2%)
	if cand.VWAP > 0 {
		diffPct := ((cand.LTP - cand.VWAP) / cand.VWAP) * 100.0
		if (cand.Direction == "bullish" || cand.Direction == "long") && (diffPct < 0 || diffPct > 0.2) {
			return EntryCheck{Passed: false, Reason: fmt.Sprintf("price %.2f not pulled back within 0.2%% above VWAP %.2f", cand.LTP, cand.VWAP)}
		}
		if (cand.Direction == "bearish" || cand.Direction == "short") && (diffPct > 0 || diffPct < -0.2) {
			return EntryCheck{Passed: false, Reason: fmt.Sprintf("price %.2f not pulled back within 0.2%% below VWAP %.2f", cand.LTP, cand.VWAP)}
		}
	}

	// 2. Volume confirmation (> 1.2x avg of last 20 bars)
	if cand.AvgVolume20 > 0 && float64(cand.BarVolume) <= 1.2*cand.AvgVolume20 {
		return EntryCheck{Passed: false, Reason: fmt.Sprintf("volume %d <= 1.2x avg %.0f", cand.BarVolume, cand.AvgVolume20)}
	}

	// 3. Bid-ask spread (< 0.1% of LTP)
	if cand.Ask > cand.Bid && cand.Ask > 0 {
		spreadPct := ((cand.Ask - cand.Bid) / cand.LTP) * 100.0
		if spreadPct >= 0.1 {
			return EntryCheck{Passed: false, Reason: fmt.Sprintf("spread %.3f%% >= 0.1%%", spreadPct)}
		}
	}

	// 4. Option delta (0.35 <= |delta| <= 0.65)
	if cand.IsOption {
		absD := math.Abs(cand.Delta)
		if absD < 0.35 || absD > 0.65 {
			return EntryCheck{Passed: false, Reason: fmt.Sprintf("option delta %.2f outside [0.35, 0.65]", absD)}
		}
	}

	// 5. Multi-TF confluence (>= 0.5)
	if cand.MTFConfluence < 0.5 {
		return EntryCheck{Passed: false, Reason: fmt.Sprintf("MTF confluence %.2f < 0.50", cand.MTFConfluence)}
	}

	buf := cand.LTP * 0.0005
	suggested := cand.LTP + buf
	if cand.Direction == "bearish" || cand.Direction == "short" {
		suggested = cand.LTP - buf
	}
	return EntryCheck{
		Passed:         true,
		Reason:         "all smart entry checks passed",
		SuggestedPrice: math.Round(suggested*100) / 100,
		Confidence:     math.Min(1.0, cand.MTFConfluence+0.2),
	}
}
