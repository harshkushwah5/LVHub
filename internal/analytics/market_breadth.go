package analytics

import (
	"context"
	"math"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// BreadthSummary summarizes advance/decline counts, ratio, and breadth thrust.
type BreadthSummary struct {
	Advances      int     `json:"advances"`
	Declines      int     `json:"declines"`
	Unchanged     int     `json:"unchanged"`
	ADRatio       float64 `json:"ad_ratio"`
	AdvanceVolume int64   `json:"advance_volume"`
	DeclineVolume int64   `json:"decline_volume"`
	NewHighs      int     `json:"new_highs"`
	NewLows       int     `json:"new_lows"`
	BreadthThrust bool    `json:"breadth_thrust"`
	BullishVol    bool    `json:"bullish_volume_confirmation"`
}

// BreadthAnalyzer computes NIFTY 50 advance/decline and volume breadth.
type BreadthAnalyzer struct {
	angel *clients.AngelClient
	store *storage.Store
	log   zerolog.Logger
}

// NewBreadthAnalyzer constructs a BreadthAnalyzer.
func NewBreadthAnalyzer(angel *clients.AngelClient, store *storage.Store, log zerolog.Logger) *BreadthAnalyzer {
	return &BreadthAnalyzer{angel: angel, store: store, log: log}
}

// ComputeBreadth computes advances, declines, A/D ratio, thrust, and stores in market_breadth.
func (ba *BreadthAnalyzer) ComputeBreadth(ctx context.Context, quotes []clients.Quote) BreadthSummary {
	var sum BreadthSummary
	for _, q := range quotes {
		switch {
		case q.LTP > q.Close && q.Close > 0:
			sum.Advances++
		case q.LTP < q.Close && q.Close > 0:
			sum.Declines++
		default:
			sum.Unchanged++
		}
		if q.High > 0 && q.LTP >= q.High {
			sum.NewHighs++
		} else if q.Low > 0 && q.LTP <= q.Low {
			sum.NewLows++
		}
	}
	if sum.Declines > 0 {
		sum.ADRatio = math.Round((float64(sum.Advances)/float64(sum.Declines))*100) / 100
	} else if sum.Advances > 0 {
		sum.ADRatio = float64(sum.Advances)
	}
	sum.BreadthThrust = sum.Advances > 2*sum.Declines && sum.Advances > 0
	sum.BullishVol = sum.AdvanceVolume > 2*sum.DeclineVolume && sum.AdvanceVolume > 0

	if ba.store != nil {
		_ = ba.store.InsertBreadth(ctx, storage.MarketBreadth{
			Advances:      sum.Advances,
			Declines:      sum.Declines,
			Unchanged:     sum.Unchanged,
			AdvanceVolume: sum.AdvanceVolume,
			DeclineVolume: sum.DeclineVolume,
			NewHighs:      sum.NewHighs,
			NewLows:       sum.NewLows,
		})
	}
	return sum
}
