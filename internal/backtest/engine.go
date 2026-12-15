package backtest

import (
	"context"
	"math"
	"time"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/agents"
	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// BacktestConfig configures a walk-forward backtest run.
type BacktestConfig struct {
	Strategy   string
	Symbol     string
	Timeframe  string
	StartDate  time.Time
	EndDate    time.Time
	TrainRatio float64 // default 0.7
	Params     map[string]any
}

// PeriodResult summarizes metrics for either train or test split.
type PeriodResult struct {
	TotalTrades  int     `json:"total_trades"`
	WinRate      float64 `json:"win_rate"`
	AvgPnL       float64 `json:"avg_pnl"`
	TotalPnL     float64 `json:"total_pnl"`
	MaxDrawdown  float64 `json:"max_drawdown"`
	SharpeRatio  float64 `json:"sharpe_ratio"`
	ProfitFactor float64 `json:"profit_factor"`
}

// BacktestResult combines out-of-sample test metrics with train comparison.
type BacktestResult struct {
	TotalTrades  int           `json:"total_trades"`
	WinRate      float64       `json:"win_rate"`
	AvgPnL       float64       `json:"avg_pnl"`
	TotalPnL     float64       `json:"total_pnl"`
	MaxDrawdown  float64       `json:"max_drawdown"`
	SharpeRatio  float64       `json:"sharpe_ratio"`
	ProfitFactor float64       `json:"profit_factor"`
	Overfitting  bool          `json:"overfitting"`
	TrainResult  *PeriodResult `json:"train_result"`
	TestResult   *PeriodResult `json:"test_result"`
}

// BacktestEngine runs 70/30 walk-forward validation on historical candles.
type BacktestEngine struct {
	angel *clients.AngelClient
	store *storage.Store
	log   zerolog.Logger
}

// NewBacktestEngine constructs a BacktestEngine.
func NewBacktestEngine(angel *clients.AngelClient, log zerolog.Logger) *BacktestEngine {
	return &BacktestEngine{angel: angel, log: log}
}

// AttachStore attaches PostgreSQL storage so BacktestEngine prefers historical_candles.
func (e *BacktestEngine) AttachStore(store *storage.Store) {
	e.store = store
}

// Run executes walk-forward backtesting, preferring historical_candles before Angel API.
func (e *BacktestEngine) Run(ctx context.Context, cfg BacktestConfig) (BacktestResult, error) {
	tok := clients.AngelSymbolTokens[cfg.Symbol]
	if tok == "" {
		tok = clients.AngelSymbolTokens["NIFTY"]
	}
	tf := cfg.Timeframe
	if tf == "" {
		tf = "FIVE_MINUTE"
	}
	if e.store != nil {
		if hBars, err := e.store.GetHistoricalCandles(ctx, cfg.Symbol, tf, cfg.StartDate, cfg.EndDate); err == nil && len(hBars) >= 30 {
			candles := make([]clients.Candle, len(hBars))
			for i, b := range hBars {
				candles[i] = clients.Candle{
					Timestamp: b.BarTime, Open: b.Open, High: b.High, Low: b.Low, Close: b.Close, Volume: b.Volume,
				}
			}
			return e.RunOnCandles(cfg, candles), nil
		}
	}
	candles, err := e.angel.GetHistoricalCandles(ctx, "NSE", cfg.Symbol, tok, tf, cfg.StartDate, cfg.EndDate)
	if err != nil {
		return BacktestResult{}, err
	}
	return e.RunOnCandles(cfg, candles), nil
}

// RunOnCandles runs 70/30 walk-forward validation on an in-memory candle slice.
func (e *BacktestEngine) RunOnCandles(cfg BacktestConfig, candles []clients.Candle) BacktestResult {
	ratio := cfg.TrainRatio
	if ratio <= 0 || ratio >= 1 {
		ratio = 0.7
	}
	if len(candles) < 30 {
		return BacktestResult{}
	}
	split := int(float64(len(candles)) * ratio)
	train := evalPeriod(cfg.Strategy, cfg.Symbol, candles[:split])
	test := evalPeriod(cfg.Strategy, cfg.Symbol, candles[split:])

	overfit := train.TotalPnL > 0 && test.TotalPnL < train.TotalPnL*0.3
	return BacktestResult{
		TotalTrades:  test.TotalTrades,
		WinRate:      test.WinRate,
		AvgPnL:       test.AvgPnL,
		TotalPnL:     test.TotalPnL,
		MaxDrawdown:  test.MaxDrawdown,
		SharpeRatio:  test.SharpeRatio,
		ProfitFactor: test.ProfitFactor,
		Overfitting:  overfit,
		TrainResult:  &train,
		TestResult:   &test,
	}
}

func evalPeriod(strategy, symbol string, candles []clients.Candle) PeriodResult {
	var m agents.StrategyMetrics
	switch strategy {
	case "orb":
		m = agents.BacktestORB(symbol, candles)
	case "vwap_bounce":
		m = agents.BacktestVWAPBounce(symbol, candles)
	default:
		m = agents.BacktestMACrossover(symbol, candles)
	}
	// Approximate Sharpe using 6% annual Indian risk-free rate scaled per trade
	sharpe := 0.0
	if m.MaxDrawdown > 0 && m.TotalTrades > 0 {
		rfPerTrade := 0.06 / 252.0
		sharpe = math.Round(((m.AvgPnL/15000.0 - rfPerTrade)/(m.MaxDrawdown/15000.0))*100) / 100
	}
	pf := 1.0
	if m.TotalPnL > 0 && m.MaxDrawdown > 0 {
		pf = math.Round(((m.TotalPnL+m.MaxDrawdown)/m.MaxDrawdown)*100) / 100
	} else if m.TotalPnL < 0 {
		pf = 0.5
	}
	return PeriodResult{
		TotalTrades:  m.TotalTrades,
		WinRate:      m.WinRate,
		AvgPnL:       m.AvgPnL,
		TotalPnL:     m.TotalPnL,
		MaxDrawdown:  m.MaxDrawdown,
		SharpeRatio:  sharpe,
		ProfitFactor: pf,
	}
}
