"""Walk-forward strategy backtesting engine for the Strategy Testing Agent."""

from __future__ import annotations

import numpy as np

from src.preprocessing.features import bars_to_dataframe, compute_technical_features
from src.schemas.multi_agent import BacktestRequest, BacktestResult


def run_strategy_backtest(request: BacktestRequest) -> BacktestResult:
    """Backtest an EMA-crossover + RSI-filter strategy on OHLCV bars."""
    if request.fast_span >= request.slow_span:
        raise ValueError("fast_span must be strictly less than slow_span")

    df = bars_to_dataframe(request.bars)
    feat = compute_technical_features(
        df,
        fast_span=request.fast_span,
        slow_span=request.slow_span,
    )

    closes = feat["close"].to_numpy(dtype=float)
    ema_fast = feat["ema_fast"].to_numpy(dtype=float)
    ema_slow = feat["ema_slow"].to_numpy(dtype=float)
    rsi = feat["rsi_14"].to_numpy(dtype=float)

    fee_rate = request.fee_bps / 10_000.0
    cash = request.initial_capital
    units = 0.0
    entry_price = 0.0
    trade_pnls: list[float] = []
    equity_curve: list[float] = [cash]

    for idx in range(1, len(closes)):
        price = float(closes[idx])
        prev_fast, prev_slow = float(ema_fast[idx - 1]), float(ema_slow[idx - 1])
        cur_fast, cur_slow = float(ema_fast[idx]), float(ema_slow[idx])

        if units == 0.0:
            crossed_up = prev_fast <= prev_slow and cur_fast > cur_slow
            bullish_start = idx == 1 and cur_fast > cur_slow
            if (crossed_up or bullish_start) and float(rsi[idx]) < 78.0:
                units = (cash * (1.0 - fee_rate)) / price
                cash = 0.0
                entry_price = price
        else:
            stop_hit = (
                request.stop_loss_pct is not None
                and price <= entry_price * (1.0 - request.stop_loss_pct)
            )
            crossed_down = cur_fast < cur_slow
            if stop_hit or crossed_down or idx == len(closes) - 1:
                gross_proceeds = units * price
                net_proceeds = gross_proceeds * (1.0 - fee_rate)
                cost_basis = units * entry_price
                trade_pnls.append(net_proceeds - cost_basis)
                cash = net_proceeds
                units = 0.0
                entry_price = 0.0

        mark_to_market = cash + units * price
        equity_curve.append(mark_to_market)

    equity_arr = np.asarray(equity_curve, dtype=float)
    bar_returns = np.diff(equity_arr) / np.where(equity_arr[:-1] > 0, equity_arr[:-1], 1.0)
    mean_ret = float(np.mean(bar_returns)) if len(bar_returns) > 0 else 0.0
    std_ret = float(np.std(bar_returns, ddof=1)) if len(bar_returns) > 1 else 0.0
    sharpe = (mean_ret / std_ret) * float(np.sqrt(252 * 24)) if std_ret > 1e-12 else 0.0

    peaks = np.maximum.accumulate(equity_arr)
    drawdowns = (peaks - equity_arr) / np.where(peaks > 0, peaks, 1.0)
    max_dd = float(np.clip(np.max(drawdowns), 0.0, 1.0))

    total_return_pct = (equity_arr[-1] - request.initial_capital) / request.initial_capital
    total_trades = len(trade_pnls)
    wins = [p for p in trade_pnls if p > 0]
    losses = [abs(p) for p in trade_pnls if p < 0]
    win_rate = len(wins) / total_trades if total_trades > 0 else 0.0
    if losses:
        profit_factor = sum(wins) / sum(losses)
    elif wins:
        profit_factor = 99.0
    else:
        profit_factor = 0.0

    passed = (
        total_trades >= 2
        and sharpe > 0.0
        and max_dd <= 0.35
        and total_return_pct > 0.0
    )

    notes: list[str] = []
    if total_trades < 2:
        notes.append("Insufficient trade signals (<2) in evaluation window.")
    if sharpe <= 0.0:
        notes.append("Risk-adjusted Sharpe ratio is non-positive.")
    if max_dd > 0.35:
        notes.append(f"Max drawdown {max_dd:.1%} exceeded 35% threshold.")
    if passed:
        notes.append("Strategy passed walk-forward validation thresholds.")

    return BacktestResult(
        symbol=request.symbol,
        timeframe=request.timeframe,
        strategy_name=f"ema_{request.fast_span}_{request.slow_span}_rsi",
        total_bars=len(closes),
        total_trades=total_trades,
        win_rate=round(win_rate, 4),
        total_return_pct=round(total_return_pct, 4),
        annualized_sharpe=round(sharpe, 4),
        max_drawdown_pct=round(max_dd, 4),
        profit_factor=round(profit_factor, 4),
        passed_validation=passed,
        notes=notes,
    )
