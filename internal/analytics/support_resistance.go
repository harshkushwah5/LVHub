package analytics

import (
	"context"
	"math"
	"sort"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// DetectedLevel represents a merged support or resistance zone.
type DetectedLevel struct {
	Symbol    string  `json:"symbol"`
	LevelType string  `json:"level_type"` // support or resistance
	Price     float64 `json:"price"`
	Strength  int     `json:"strength"`
	Timeframe string  `json:"timeframe"`
}

// SRDetector identifies swing high/low support & resistance levels and merges nearby zones (<=0.3%).
type SRDetector struct {
	angel *clients.AngelClient
	store *storage.Store
	log   zerolog.Logger
}

// NewSRDetector constructs an SRDetector.
func NewSRDetector(angel *clients.AngelClient, store *storage.Store, log zerolog.Logger) *SRDetector {
	return &SRDetector{angel: angel, store: store, log: log}
}

// DetectFromCandles finds 2-bar confirmed swing highs/lows, merges within 0.3%, and classifies vs spot.
func (d *SRDetector) DetectFromCandles(ctx context.Context, symbol, timeframe string, spot float64, candles []clients.Candle) []DetectedLevel {
	if len(candles) < 5 {
		return nil
	}

	var rawLevels []DetectedLevel
	for i := 2; i < len(candles)-2; i++ {
		hi := candles[i].High
		if hi > candles[i-1].High && hi > candles[i-2].High && hi > candles[i+1].High && hi > candles[i+2].High {
			rawLevels = append(rawLevels, DetectedLevel{Symbol: symbol, Price: hi, Strength: 1, Timeframe: timeframe})
		}
		lo := candles[i].Low
		if lo < candles[i-1].Low && lo < candles[i-2].Low && lo < candles[i+1].Low && lo < candles[i+2].Low {
			rawLevels = append(rawLevels, DetectedLevel{Symbol: symbol, Price: lo, Strength: 1, Timeframe: timeframe})
		}
	}

	sort.Slice(rawLevels, func(i, j int) bool { return rawLevels[i].Price < rawLevels[j].Price })

	// Merge nearby levels within 0.3% and sum their strength
	var merged []DetectedLevel
	for _, lv := range rawLevels {
		if len(merged) > 0 {
			last := &merged[len(merged)-1]
			if last.Price > 0 && math.Abs(lv.Price-last.Price)/last.Price <= 0.003 {
				last.Strength += lv.Strength
				continue
			}
		}
		merged = append(merged, lv)
	}

	for i := range merged {
		if merged[i].Price >= spot {
			merged[i].LevelType = "resistance"
		} else {
			merged[i].LevelType = "support"
		}
		if d.store != nil {
			_ = d.store.UpsertSRLevel(ctx, symbol, merged[i].LevelType, merged[i].Price, timeframe)
		}
	}
	return merged
}
