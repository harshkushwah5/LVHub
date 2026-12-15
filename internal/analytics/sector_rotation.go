package analytics

import (
	"context"
	"math"
	"sort"
	"time"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// SectorIndices lists the 8 tracked NIFTY sector indices and Angel tokens.
var SectorIndices = map[string]string{
	"NIFTY IT":     "99926008",
	"NIFTY Bank":   "99926009",
	"NIFTY Pharma": "99926023",
	"NIFTY Auto":   "99926029",
	"NIFTY FMCG":   "99926021",
	"NIFTY Metal":  "99926030",
	"NIFTY Realty": "99926034",
	"NIFTY Energy": "99926020",
}

// SectorMomentum holds 1-day, 5-day, and 20-day changes for a sector.
type SectorMomentum struct {
	SectorName  string  `json:"sector_name"`
	IndexValue  float64 `json:"index_value"`
	Change1D    float64 `json:"change_1d_pct"`
	Change5D    float64 `json:"change_5d_pct"`
	Change20D   float64 `json:"change_20d_pct"`
}

// SectorRotation tracks momentum and rotation across NIFTY sector indices.
type SectorRotation struct {
	angel *clients.AngelClient
	store *storage.Store
	log   zerolog.Logger
}

// NewSectorRotation constructs a SectorRotation analyzer.
func NewSectorRotation(angel *clients.AngelClient, store *storage.Store, log zerolog.Logger) *SectorRotation {
	return &SectorRotation{angel: angel, store: store, log: log}
}

// Analyze fetches daily candles for each sector, computes 1d/5d/20d changes, ranks by 5d momentum, and stores in DB.
func (sr *SectorRotation) Analyze(ctx context.Context) ([]SectorMomentum, error) {
	now := time.Now().UTC()
	from := now.AddDate(0, 0, -35)
	var list []SectorMomentum

	for name, tok := range SectorIndices {
		candles, err := sr.angel.GetHistoricalCandles(ctx, "NSE", name, tok, "ONE_DAY", from, now)
		if err != nil || len(candles) < 2 {
			continue
		}
		cur := candles[len(candles)-1].Close
		prev1 := candles[len(candles)-2].Close
		prev5 := candles[maxZero(len(candles)-6)].Close
		prev20 := candles[0].Close

		sm := SectorMomentum{
			SectorName: name,
			IndexValue: cur,
			Change1D:   pctChange(prev1, cur),
			Change5D:   pctChange(prev5, cur),
			Change20D:  pctChange(prev20, cur),
		}
		list = append(list, sm)

		if sr.store != nil {
			_ = sr.store.InsertSectorData(ctx, storage.SectorData{
				SectorName: name,
				IndexValue: cur,
				ChangePct:  sm.Change5D,
				Volume:     candles[len(candles)-1].Volume,
			})
		}
	}

	sort.Slice(list, func(i, j int) bool {
		return list[i].Change5D > list[j].Change5D
	})
	return list, nil
}

func pctChange(prev, cur float64) float64 {
	if prev <= 0 {
		return 0
	}
	return math.Round(((cur-prev)/prev)*10000) / 100
}

func maxZero(v int) int {
	if v < 0 {
		return 0
	}
	return v
}
