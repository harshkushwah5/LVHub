package correlation

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/eventbus"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// CorrelationEngine computes 60-day rolling Pearson correlations between index pairs.
type CorrelationEngine struct {
	angel *clients.AngelClient
	store *storage.Store
	bus   *eventbus.EventBus
	log   zerolog.Logger
}

// NewCorrelationEngine constructs a CorrelationEngine.
func NewCorrelationEngine(angel *clients.AngelClient, store *storage.Store, bus *eventbus.EventBus, log zerolog.Logger) *CorrelationEngine {
	return &CorrelationEngine{angel: angel, store: store, bus: bus, log: log}
}

// Pearson computes the Pearson correlation coefficient between two equal-length series.
func Pearson(x, y []float64) float64 {
	n := len(x)
	if len(y) < n {
		n = len(y)
	}
	if n < 2 {
		return 0
	}
	var sx, sy float64
	for i := 0; i < n; i++ {
		sx += x[i]
		sy += y[i]
	}
	mx := sx / float64(n)
	my := sy / float64(n)

	var num, dx2, dy2 float64
	for i := 0; i < n; i++ {
		dx := x[i] - mx
		dy := y[i] - my
		num += dx * dy
		dx2 += dx * dx
		dy2 += dy * dy
	}
	den := math.Sqrt(dx2 * dy2)
	if den == 0 {
		return 0
	}
	return math.Round((num/den)*10000) / 10000
}

// ComputeAndStore calculates rolling correlations and alerts if shift > 0.3 vs previous.
func (ce *CorrelationEngine) ComputeAndStore(ctx context.Context, series map[string][]float64, prev map[string]float64) map[string]float64 {
	pairs := [][2]string{
		{"NIFTY", "BANKNIFTY"},
		{"NIFTY", "INDIAVIX"},
		{"NIFTY", "NIFTY_IT"},
	}
	out := make(map[string]float64)
	for _, p := range pairs {
		a, okA := series[p[0]]
		b, okB := series[p[1]]
		if !okA || !okB {
			continue
		}
		name := p[0] + "-" + p[1]
		corr := Pearson(a, b)
		out[name] = corr
		if ce.store != nil {
			if err := ce.store.UpsertCorrelation(ctx, name, corr, 60); err != nil {
				ce.log.Warn().Err(err).Msg("upsert correlation failed")
			}
		}
		if prevCorr, ok := prev[name]; ok && math.Abs(corr-prevCorr) > 0.3 && ce.bus != nil {
			if err := ce.bus.Publish(ctx, eventbus.NewRiskAlertEvent(fmt.Sprintf("%s correlation shifted %.2f -> %.2f", name, prevCorr, corr), "medium")); err != nil {
				ce.log.Warn().Err(err).Msg("publish risk alert event failed")
			}
		}
	}
	return out
}

// ComputeDaily fetches 60 daily closes for NIFTY, BANKNIFTY, and VIX and stores correlations.
func (ce *CorrelationEngine) ComputeDaily(ctx context.Context) (map[string]float64, error) {
	return ce.RunDaily(ctx)
}

// RunDaily fetches 60 daily closes for NIFTY, BANKNIFTY, and VIX (preferring historical tables) and stores correlations.
func (ce *CorrelationEngine) RunDaily(ctx context.Context) (map[string]float64, error) {
	now := time.Now().UTC()
	from := now.AddDate(0, 0, -90)
	series := make(map[string][]float64)
	for _, sym := range []string{"NIFTY", "BANKNIFTY", "INDIAVIX"} {
		if ce.store != nil {
			if sym == "INDIAVIX" {
				if vixBars, err := ce.store.GetHistoricalVIX(ctx, from, now); err == nil && len(vixBars) >= 20 {
					closes := make([]float64, len(vixBars))
					for i, v := range vixBars {
						closes[i] = v.Close
					}
					series[sym] = closes
					continue
				}
			} else if hBars, err := ce.store.GetHistoricalCandles(ctx, sym, "ONE_DAY", from, now); err == nil && len(hBars) >= 20 {
				closes := make([]float64, len(hBars))
				for i, c := range hBars {
					closes[i] = c.Close
				}
				series[sym] = closes
				continue
			}
		}
		if ce.angel == nil {
			continue
		}
		candles, err := ce.angel.GetHistoricalCandles(ctx, "NSE", sym, clients.AngelSymbolTokens[sym], "ONE_DAY", from, now)
		if err != nil {
			continue
		}
		closes := make([]float64, len(candles))
		for i, c := range candles {
			closes[i] = c.Close
		}
		series[sym] = closes
	}
	return ce.ComputeAndStore(ctx, series, nil), nil
}
