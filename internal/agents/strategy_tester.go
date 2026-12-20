package agents

import (
	"context"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/config"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// StrategyMetrics summarizes backtest performance for one strategy.
type StrategyMetrics struct {
	StrategyName string  `json:"strategy_name"`
	Symbol       string  `json:"symbol"`
	WinRate      float64 `json:"win_rate"`
	AvgPnL       float64 `json:"avg_pnl"`
	MaxDrawdown  float64 `json:"max_drawdown"`
	TotalTrades  int     `json:"total_trades"`
	TotalPnL     float64 `json:"total_pnl"`
}

// StrategyTesterAgent backtests ORB, VWAP bounce, and MA crossover over the last 20 sessions.
type StrategyTesterAgent struct {
	provider   MarketDataProvider
	store      *storage.Store
	strategies []config.StrategyConfig
	symbol     string
}

// NewStrategyTesterAgent constructs a StrategyTesterAgent.
func NewStrategyTesterAgent(provider MarketDataProvider, store *storage.Store, strategies []config.StrategyConfig, symbol string) *StrategyTesterAgent {
	if symbol == "" {
		symbol = "NIFTY"
	}
	if len(strategies) == 0 {
		strategies = []config.StrategyConfig{
			{Name: "orb", Interval: "FIVE_MINUTE", Sessions: 20},
			{Name: "vwap_bounce", Interval: "FIVE_MINUTE", Sessions: 20},
			{Name: "ma_crossover", Interval: "FIFTEEN_MINUTE", Sessions: 20},
		}
	}
	return &StrategyTesterAgent{provider: provider, store: store, strategies: strategies, symbol: symbol}
}

// Name returns the agent identifier.
func (a *StrategyTesterAgent) Name() string { return "strategy_tester" }

// BacktestORB simulates Opening Range Breakout (first 15m high/low; SL opposite side).
func BacktestORB(symbol string, candles []clients.Candle) StrategyMetrics {
	if len(candles) < 6 {
		return StrategyMetrics{StrategyName: "orb", Symbol: symbol}
	}
	byDay := groupByDate(candles)
	var pnls []float64
	for _, dayBars := range byDay {
		if len(dayBars) < 5 {
			continue
		}
		orbHi := math.Max(dayBars[0].High, math.Max(dayBars[1].High, dayBars[2].High))
		orbLo := math.Min(dayBars[0].Low, math.Min(dayBars[1].Low, dayBars[2].Low))
		for i := 3; i < len(dayBars); i++ {
			b := dayBars[i]
			if b.Close > orbHi {
				exit := dayBars[len(dayBars)-1].Close
				for j := i + 1; j < len(dayBars); j++ {
					if dayBars[j].Low <= orbLo {
						exit = orbLo
						break
					}
				}
				pnls = append(pnls, exit-b.Close)
				break
			} else if b.Close < orbLo {
				exit := dayBars[len(dayBars)-1].Close
				for j := i + 1; j < len(dayBars); j++ {
					if dayBars[j].High >= orbHi {
						exit = orbHi
						break
					}
				}
				pnls = append(pnls, b.Close-exit)
				break
			}
		}
	}
	return summarizeTrades("orb", symbol, pnls)
}

// BacktestVWAPBounce simulates touching session VWAP from above (long) or below (short).
func BacktestVWAPBounce(symbol string, candles []clients.Candle) StrategyMetrics {
	if len(candles) < 5 {
		return StrategyMetrics{StrategyName: "vwap_bounce", Symbol: symbol}
	}
	var pv, vol float64
	var pnls []float64
	for i := 1; i < len(candles)-1; i++ {
		c := candles[i]
		typ := (c.High + c.Low + c.Close) / 3.0
		pv += typ * float64(c.Volume)
		vol += float64(c.Volume)
		if vol == 0 {
			continue
		}
		vwap := pv / vol
		prev := candles[i-1]
		next := candles[i+1]
		if prev.Close > vwap && c.Low <= vwap && c.Close > vwap {
			pnls = append(pnls, next.Close-c.Close)
		} else if prev.Close < vwap && c.High >= vwap && c.Close < vwap {
			pnls = append(pnls, c.Close-next.Close)
		}
	}
	return summarizeTrades("vwap_bounce", symbol, pnls)
}

// BacktestMACrossover simulates 9-EMA crossing over/under 21-EMA.
func BacktestMACrossover(symbol string, candles []clients.Candle) StrategyMetrics {
	if len(candles) < 25 {
		return StrategyMetrics{StrategyName: "ma_crossover", Symbol: symbol}
	}
	closes := make([]float64, len(candles))
	for i, c := range candles {
		closes[i] = c.Close
	}
	ema9 := emaSeries(9, closes)
	ema21 := emaSeries(21, closes)

	var pnls []float64
	pos := 0 // 1 long, -1 short
	entry := 0.0
	for i := 21; i < len(candles); i++ {
		if ema9[i] > ema21[i] && ema9[i-1] <= ema21[i-1] {
			if pos == -1 {
				pnls = append(pnls, entry-candles[i].Close)
			}
			pos = 1
			entry = candles[i].Close
		} else if ema9[i] < ema21[i] && ema9[i-1] >= ema21[i-1] {
			if pos == 1 {
				pnls = append(pnls, candles[i].Close-entry)
			}
			pos = -1
			entry = candles[i].Close
		}
	}
	if pos == 1 {
		pnls = append(pnls, candles[len(candles)-1].Close-entry)
	} else if pos == -1 {
		pnls = append(pnls, entry-candles[len(candles)-1].Close)
	}
	return summarizeTrades("ma_crossover", symbol, pnls)
}

func summarizeTrades(name, symbol string, pnls []float64) StrategyMetrics {
	m := StrategyMetrics{StrategyName: name, Symbol: symbol, TotalTrades: len(pnls)}
	if len(pnls) == 0 {
		return m
	}
	var wins int
	var sum, eq, peak, maxDD float64
	for _, p := range pnls {
		sum += p
		if p > 0 {
			wins++
		}
		eq += p
		if eq > peak {
			peak = eq
		}
		if dd := peak - eq; dd > maxDD {
			maxDD = dd
		}
	}
	m.WinRate = math.Round((float64(wins)/float64(len(pnls)))*10000) / 100
	m.AvgPnL = math.Round((sum/float64(len(pnls)))*100) / 100
	m.TotalPnL = math.Round(sum*100) / 100
	m.MaxDrawdown = math.Round(maxDD*100) / 100
	return m
}

func emaSeries(period int, vals []float64) []float64 {
	out := make([]float64, len(vals))
	if len(vals) == 0 {
		return out
	}
	k := 2.0 / float64(period+1)
	out[0] = vals[0]
	for i := 1; i < len(vals); i++ {
		out[i] = vals[i]*k + out[i-1]*(1.0-k)
	}
	return out
}

func groupByDate(candles []clients.Candle) [][]clients.Candle {
	m := make(map[string][]clients.Candle)
	var keys []string
	for _, c := range candles {
		d := c.Timestamp.Format("2006-01-02")
		if _, ok := m[d]; !ok {
			keys = append(keys, d)
		}
		m[d] = append(m[d], c)
	}
	sort.Strings(keys)
	out := make([][]clients.Candle, 0, len(keys))
	for _, k := range keys {
		out = append(out, m[k])
	}
	return out
}

// Run backtests each configured strategy, stores results, and emits top-3 strategy_ranking signals.
func (a *StrategyTesterAgent) Run(ctx context.Context) (*AgentReport, error) {
	now := time.Now().UTC()
	from := now.AddDate(0, 0, -28)
	token := clients.AngelSymbolTokens[a.symbol]
	if token == "" {
		token = clients.AngelSymbolTokens["NIFTY"]
	}

	var results []StrategyMetrics
	for _, sc := range a.strategies {
		interval := sc.Interval
		if interval == "" {
			interval = "FIVE_MINUTE"
		}
		candles, err := a.provider.GetHistoricalCandles(ctx, "NSE", a.symbol, token, interval, from, now)
		if err != nil {
			continue
		}
		var m StrategyMetrics
		switch sc.Name {
		case "orb":
			m = BacktestORB(a.symbol, candles)
		case "vwap_bounce":
			m = BacktestVWAPBounce(a.symbol, candles)
		case "ma_crossover":
			m = BacktestMACrossover(a.symbol, candles)
		default:
			m = BacktestMACrossover(a.symbol, candles)
		}
		results = append(results, m)
		if a.store != nil {
			if _, err := a.store.InsertStrategyResult(ctx, storage.StrategyResultRow{
				StrategyName: m.StrategyName,
				Symbol:       m.Symbol,
				PnL:          m.TotalPnL,
				Result: map[string]any{
					"win_rate":     m.WinRate,
					"avg_pnl":      m.AvgPnL,
					"max_drawdown": m.MaxDrawdown,
					"total_trades": m.TotalTrades,
				},
			}); err != nil {
				log.Warn().Err(err).Msg("insert strategy result failed")
			}
		}
	}
	if len(results) == 0 {
		return nil, fmt.Errorf("no strategy backtest results produced")
	}

	sort.Slice(results, func(i, j int) bool {
		return results[i].AvgPnL > results[j].AvgPnL
	})
	top := results
	if len(top) > 3 {
		top = top[:3]
	}

	// strategy_tester does not vote on market direction: a backtest's average P&L says how a
	// strategy did over the last sessions, not where the market goes next. Its signals are neutral;
	// rankings, win rate and average P&L stay in the report data.
	var sigs []Signal
	for _, r := range top {
		dir := "neutral"
		strength := math.Min(1.0, math.Max(0.2, r.WinRate/100.0))
		sigs = append(sigs, Signal{
			Type:      "strategy_ranking",
			Symbol:    a.symbol,
			Direction: dir,
			Strength:  math.Round(strength*1000) / 1000,
		})
	}

	data := map[string]any{"rankings": top}
	rep := &AgentReport{
		Agent:      a.Name(),
		ReportType: "strategy_ranking",
		Symbol:     a.symbol,
		Data:       data,
		Signals:    sigs,
		Confidence: sigs[0].Strength,
		Timestamp:  now,
	}
	if a.store != nil {
		if _, err := a.store.InsertReport(ctx, a.Name(), rep.ReportType, rep.Symbol, rep.Data, rep.Confidence); err != nil {
			log.Warn().Err(err).Msg("insert report failed")
		}
		for _, s := range sigs {
			if _, err := a.store.InsertSignal(ctx, a.Name(), s.Type, s.Symbol, s.Direction, s.Strength, data); err != nil {
				log.Warn().Err(err).Msg("insert signal failed")
			}
		}
	}
	return rep, nil
}
