"""Walk-forward strategy backtesting engine for the Strategy Testing Agent."""

from __future__ import annotations

from typing import Any

import numpy as np

from src.preprocessing.features import bars_to_dataframe, compute_technical_features
from src.schemas.contracts import OHLCVBar
from src.schemas.multi_agent import BacktestRequest, BacktestResult

SUPPORTED_STRATEGIES = ("ema_crossover", "donchian", "atr_trailing")


def _simulate_equity_and_metrics(
    symbol: str,
    timeframe: str,
    strategy_name: str,
    closes: np.ndarray,
    highs: np.ndarray,
    lows: np.ndarray,
    feat: Any,
    strategy_type: str,
    initial_capital: float = 100_000.0,
    fee_bps: float = 10.0,
    stop_loss_pct: float | None = 0.03,
    donchian_window: int = 14,
    atr_mult: float = 2.0,
) -> tuple[BacktestResult, float, list[float]]:
    """Simulate trades for ema_crossover, donchian, or atr_trailing and compute full metrics."""
    ema_fast = feat["ema_fast"].to_numpy(dtype=float)
    ema_slow = feat["ema_slow"].to_numpy(dtype=float)
    rsi = feat["rsi_14"].to_numpy(dtype=float)
    atr = feat["atr_14"].to_numpy(dtype=float)

    fee_rate = fee_bps / 10_000.0
    cash = initial_capital
    units = 0.0
    entry_price = 0.0
    peak_price = 0.0
    trade_pnls: list[float] = []
    equity_curve: list[float] = [cash]

    for idx in range(1, len(closes)):
        price = float(closes[idx])
        prev_fast, prev_slow = float(ema_fast[idx - 1]), float(ema_slow[idx - 1])
        cur_fast, cur_slow = float(ema_fast[idx]), float(ema_slow[idx])

        if units == 0.0:
            enter = False
            if strategy_type == "ema_crossover":
                crossed_up = prev_fast <= prev_slow and cur_fast > cur_slow
                bullish_start = idx == 1 and cur_fast > cur_slow
                enter = (crossed_up or bullish_start) and float(rsi[idx]) < 78.0
            elif strategy_type == "donchian":
                start_idx = max(0, idx - donchian_window)
                prev_high = float(np.max(highs[start_idx:idx]))
                enter = idx >= 2 and price > prev_high
            elif strategy_type == "atr_trailing":
                enter = cur_fast > cur_slow and float(rsi[idx]) < 75.0
            else:
                raise ValueError(f"Unsupported strategy_type: {strategy_type}")

            if enter:
                units = (cash * (1.0 - fee_rate)) / price
                cash = 0.0
                entry_price = price
                peak_price = price
        else:
            peak_price = max(peak_price, price)
            stop_hit = stop_loss_pct is not None and price <= entry_price * (1.0 - stop_loss_pct)
            exit_signal = False
            if strategy_type == "ema_crossover":
                exit_signal = cur_fast < cur_slow
            elif strategy_type == "donchian":
                exit_win = max(2, donchian_window // 2)
                start_idx = max(0, idx - exit_win)
                prev_low = float(np.min(lows[start_idx:idx]))
                exit_signal = price < prev_low
            elif strategy_type == "atr_trailing":
                trail_stop = peak_price - atr_mult * float(atr[idx])
                exit_signal = price <= trail_stop or cur_fast < cur_slow

            if stop_hit or exit_signal or idx == len(closes) - 1:
                gross_proceeds = units * price
                net_proceeds = gross_proceeds * (1.0 - fee_rate)
                cost_basis = units * entry_price
                trade_pnls.append(net_proceeds - cost_basis)
                cash = net_proceeds
                units = 0.0
                entry_price = 0.0
                peak_price = 0.0

        equity_curve.append(cash + units * price)

    equity_arr = np.asarray(equity_curve, dtype=float)
    bar_returns = np.diff(equity_arr) / np.where(equity_arr[:-1] > 0, equity_arr[:-1], 1.0)
    mean_ret = float(np.mean(bar_returns)) if len(bar_returns) > 0 else 0.0
    std_ret = float(np.std(bar_returns, ddof=1)) if len(bar_returns) > 1 else 0.0
    sharpe = (mean_ret / std_ret) * float(np.sqrt(252 * 24)) if std_ret > 1e-12 else 0.0

    peaks = np.maximum.accumulate(equity_arr)
    drawdowns = (peaks - equity_arr) / np.where(peaks > 0, peaks, 1.0)
    max_dd = float(np.clip(np.max(drawdowns), 0.0, 1.0))

    total_return_pct = (equity_arr[-1] - initial_capital) / initial_capital
    total_trades = len(trade_pnls)
    wins = [p for p in trade_pnls if p > 0]
    losses = [abs(p) for p in trade_pnls if p < 0]
    win_rate = len(wins) / total_trades if total_trades > 0 else 0.0
    expectancy = sum(trade_pnls) / total_trades if total_trades > 0 else 0.0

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

    result = BacktestResult(
        symbol=symbol,
        timeframe=timeframe,
        strategy_name=strategy_name,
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
    return result, round(expectancy, 4), [round(float(v), 2) for v in equity_curve]


def run_strategy_backtest(
    request: BacktestRequest,
    strategy_type: str = "ema_crossover",
) -> BacktestResult:
    """Backtest a named strategy (ema_crossover, donchian, atr_trailing) on OHLCV bars."""
    if request.fast_span >= request.slow_span:
        raise ValueError("fast_span must be strictly less than slow_span")

    df = bars_to_dataframe(request.bars)
    feat = compute_technical_features(
        df,
        fast_span=request.fast_span,
        slow_span=request.slow_span,
    )
    name = (
        f"ema_{request.fast_span}_{request.slow_span}_rsi"
        if strategy_type == "ema_crossover"
        else strategy_type
    )
    result, _, _ = _simulate_equity_and_metrics(
        symbol=request.symbol,
        timeframe=request.timeframe,
        strategy_name=name,
        closes=feat["close"].to_numpy(dtype=float),
        highs=feat["high"].to_numpy(dtype=float),
        lows=feat["low"].to_numpy(dtype=float),
        feat=feat,
        strategy_type=strategy_type,
        initial_capital=request.initial_capital,
        fee_bps=request.fee_bps,
        stop_loss_pct=request.stop_loss_pct,
    )
    return result


def run_walk_forward_validation(
    symbol: str,
    timeframe: str,
    bars: list[OHLCVBar],
    strategy_type: str = "ema_crossover",
    train_ratio: float = 0.60,
    fast_span: int = 8,
    slow_span: int = 21,
    initial_capital: float = 100_000.0,
    fee_bps: float = 10.0,
    stop_loss_pct: float | None = 0.03,
) -> dict[str, Any]:
    """Run 60% train / 40% out-of-sample test walk-forward validation for a strategy."""
    if not 0.3 <= train_ratio <= 0.85:
        raise ValueError("train_ratio must be between 0.30 and 0.85")
    if len(bars) < 30:
        raise ValueError("At least 30 bars required for walk-forward validation")

    split_idx = max(15, min(len(bars) - 15, int(len(bars) * train_ratio)))
    train_bars = bars[:split_idx]
    test_bars = bars[split_idx:]

    def _run_slice(slice_bars: list[OHLCVBar]) -> tuple[BacktestResult, float, list[float]]:
        df = bars_to_dataframe(slice_bars)
        feat = compute_technical_features(df, fast_span=fast_span, slow_span=slow_span)
        return _simulate_equity_and_metrics(
            symbol=symbol,
            timeframe=timeframe,
            strategy_name=strategy_type,
            closes=feat["close"].to_numpy(dtype=float),
            highs=feat["high"].to_numpy(dtype=float),
            lows=feat["low"].to_numpy(dtype=float),
            feat=feat,
            strategy_type=strategy_type,
            initial_capital=initial_capital,
            fee_bps=fee_bps,
            stop_loss_pct=stop_loss_pct,
        )

    train_res, train_exp, _ = _run_slice(train_bars)
    test_res, test_exp, test_equity = _run_slice(test_bars)
    total_trades = train_res.total_trades + test_res.total_trades

    return {
        "strategy_name": strategy_type,
        "train_bars": len(train_bars),
        "test_bars": len(test_bars),
        "train": {**train_res.model_dump(mode="json"), "expectancy": train_exp},
        "test": {**test_res.model_dump(mode="json"), "expectancy": test_exp},
        "total_trades": total_trades,
        "oos_trades": test_res.total_trades,
        "annualized_sharpe": test_res.annualized_sharpe,
        "total_return_pct": test_res.total_return_pct,
        "max_drawdown_pct": test_res.max_drawdown_pct,
        "profit_factor": test_res.profit_factor,
        "win_rate": test_res.win_rate,
        "expectancy": test_exp,
        "insufficient_sample": total_trades < 30,
        "passed_validation": test_res.passed_validation,
        "equity_curve": test_equity,
    }
