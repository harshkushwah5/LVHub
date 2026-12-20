package agents

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// MarketDataProvider abstracts Angel quote/candle calls for MarketTrendAgent.
type MarketDataProvider interface {
	GetQuote(ctx context.Context, exchange, symbol, token string) (*clients.Quote, error)
	GetHistoricalCandles(ctx context.Context, exchange, symbol, token, interval string, from, to time.Time) ([]clients.Candle, error)
}

// MarketTrendVersion is recorded with every scorecard prediction; bump it whenever this agent's logic changes.
const MarketTrendVersion = "2026-12-20"

// MarketTrendAgent evaluates NIFTY 50, Bank NIFTY, India VIX, and 20-EMA regime.
type MarketTrendAgent struct {
	provider MarketDataProvider
	yahoo    *clients.YahooClient
	store    *storage.Store
}

// NewMarketTrendAgent creates a MarketTrendAgent.
func NewMarketTrendAgent(provider MarketDataProvider, store *storage.Store) *MarketTrendAgent {
	return &MarketTrendAgent{
		provider: provider,
		yahoo:    clients.NewYahooClient("", nil),
		store:    store,
	}
}

// Name returns the agent identifier.
func (a *MarketTrendAgent) Name() string { return "market_trend" }

// ComputeEMA computes standard Exponential Moving Average returning the final value.
func ComputeEMA(period int, values []float64) float64 {
	if len(values) == 0 || period <= 0 {
		return 0
	}
	k := 2.0 / float64(period+1)
	ema := values[0]
	for i := 1; i < len(values); i++ {
		ema = values[i]*k + ema*(1.0-k)
	}
	return ema
}

// ClassifyVIX categorizes India VIX into low, normal, elevated, or high.
func ClassifyVIX(vix float64) string {
	switch {
	case vix < 13.0:
		return "low"
	case vix <= 18.0:
		return "normal"
	case vix <= 25.0:
		return "elevated"
	default:
		return "high"
	}
}

// ClassifyRegime compares price against 20-EMA (within 0.3% = sideways/neutral).
func ClassifyRegime(price, ema20 float64) (regime string, direction string, strength float64) {
	if ema20 <= 0 {
		return "sideways", "neutral", 0.3
	}
	diffPct := ((price - ema20) / ema20) * 100.0
	if math.Abs(diffPct) <= 0.3 {
		return "sideways", "neutral", 0.35
	}
	strength = math.Min(1.0, 0.5+math.Abs(diffPct)/5.0)
	if diffPct > 0.3 {
		return "bullish", "bullish", math.Round(strength*1000) / 1000
	}
	return "bearish", "bearish", math.Round(strength*1000) / 1000
}

// Run fetches quotes & 20 daily candles, computes 20-EMA + VIX regime, and persists to Postgres.
func (a *MarketTrendAgent) Run(ctx context.Context) (*AgentReport, error) {
	now := time.Now().UTC()
	from := now.AddDate(0, 0, -40)

	niftyQ, err := a.provider.GetQuote(ctx, "NSE", "Nifty 50", clients.AngelSymbolTokens["NIFTY"])
	if err != nil {
		if a.yahoo != nil {
			if yq, yerr := a.yahoo.GetQuote(ctx, "NIFTY", clients.AngelSymbolTokens["NIFTY"]); yerr == nil {
				log.Warn().Err(err).Float64("ltp", yq.LTP).Msg("market_trend NIFTY quote fallback to yfinance")
				niftyQ = yq
				err = nil
			}
		}
		if err != nil {
			return nil, fmt.Errorf("fetch NIFTY quote: %w", err)
		}
	}
	bankQ, bankErr := a.provider.GetQuote(ctx, "NSE", "Nifty Bank", clients.AngelSymbolTokens["BANKNIFTY"])
	if bankErr != nil && a.yahoo != nil {
		if yq, yerr := a.yahoo.GetQuote(ctx, "BANKNIFTY", clients.AngelSymbolTokens["BANKNIFTY"]); yerr == nil {
			bankQ = yq
		}
	}
	vixQ, vixErr := a.provider.GetQuote(ctx, "NSE", "India VIX", clients.AngelSymbolTokens["INDIAVIX"])
	if vixErr != nil && a.yahoo != nil {
		if yq, yerr := a.yahoo.GetQuote(ctx, "INDIAVIX", clients.AngelSymbolTokens["INDIAVIX"]); yerr == nil {
			vixQ = yq
		}
	}

	candles, err := a.provider.GetHistoricalCandles(ctx, "NSE", "NIFTY", clients.AngelSymbolTokens["NIFTY"], "ONE_DAY", from, now)
	if err != nil {
		if a.yahoo != nil {
			if yc, yerr := a.yahoo.GetDailyCandles(ctx, "NIFTY"); yerr == nil && len(yc) > 0 {
				log.Warn().Err(err).Int("candles", len(yc)).Msg("market_trend daily candles fallback to yfinance")
				candles = yc
				err = nil
			}
		}
		if err != nil && a.store != nil {
			if hc, herr := a.store.GetHistoricalCandles(ctx, "NIFTY", "1d", from, now); herr == nil && len(hc) > 0 {
				log.Warn().Err(err).Int("candles", len(hc)).Msg("market_trend daily candles fallback to DB")
				candles = make([]clients.Candle, len(hc))
				for i, c := range hc {
					candles[i] = clients.Candle{Timestamp: c.BarTime, Open: c.Open, High: c.High, Low: c.Low, Close: c.Close, Volume: c.Volume}
				}
				err = nil
			}
		}
		if err != nil {
			return nil, fmt.Errorf("fetch NIFTY daily candles: %w", err)
		}
	}
	if len(candles) > 20 {
		candles = candles[len(candles)-20:]
	}
	closes := make([]float64, len(candles))
	for i, c := range candles {
		closes[i] = c.Close
	}
	ema20 := ComputeEMA(20, closes)
	regime, dir, strength := ClassifyRegime(niftyQ.LTP, ema20)

	vixVal := 15.0
	if vixQ != nil && vixQ.LTP > 0 {
		vixVal = vixQ.LTP
	}
	vixRegime := ClassifyVIX(vixVal)

	bankLTP := 0.0
	if bankQ != nil {
		bankLTP = bankQ.LTP
	}

	data := map[string]any{
		"nifty_ltp":     niftyQ.LTP,
		"banknifty_ltp": bankLTP,
		"india_vix":     vixVal,
		"vix_regime":    vixRegime,
		"ema20":         math.Round(ema20*100) / 100,
		"regime":        regime,
	}
	sig := Signal{
		Type:      "market_regime",
		Symbol:    "NIFTY",
		Direction: dir,
		Strength:  strength,
	}
	rep := &AgentReport{
		Agent:      a.Name(),
		ReportType: "market_regime",
		Symbol:     "NIFTY",
		Data:       data,
		Signals:    []Signal{sig},
		Confidence: strength,
		Timestamp:  now,
	}

	if a.store != nil {
		if _, err := a.store.InsertReport(ctx, a.Name(), rep.ReportType, rep.Symbol, rep.Data, rep.Confidence); err != nil {
			log.Warn().Err(err).Msg("insert report failed")
		}
		if _, err := a.store.InsertSignal(ctx, a.Name(), sig.Type, sig.Symbol, sig.Direction, sig.Strength, data); err != nil {
			log.Warn().Err(err).Msg("insert signal failed")
		}
	}
	return rep, nil
}
