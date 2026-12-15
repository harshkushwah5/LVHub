"""Real-data backtest engine simulating next-open entries, CNC charges, and slippage."""

from __future__ import annotations

import math
from collections.abc import Callable
from datetime import date
from pathlib import Path
from typing import Any

import numpy as np
import pandas as pd

from src.agents.strategy.strategies import get_strategy_fn
from src.data_ingestion.storage import load_market_data
from src.schemas.backtest import BacktestResult, Signal


def calculate_cnc_charges(buy_value: float, sell_value: float) -> float:
    """Calculate Indian equity delivery (CNC) charges (STT, exchange, SEBI, stamp, GST)."""
    stt = (buy_value + sell_value) * 0.001  # 0.1% STT on delivery buy & sell
    exchange_txn = (buy_value + sell_value) * 0.0000325
    sebi = (buy_value + sell_value) * 0.000001
    stamp = buy_value * 0.00015
    gst = (exchange_txn + sebi) * 0.18
    return round(stt + exchange_txn + sebi + stamp + gst, 4)


def run_backtest(
    strategy: str | Callable[[pd.DataFrame], list[Signal]],
    symbol: str,
    start: str,
    end: str,
    capital: float = 100_000.0,
    slippage_bps: float = 5.0,
    base_dir: str | Path = Path("data/raw/market"),
    data: pd.DataFrame | None = None,
) -> BacktestResult:
    """Run a long-only backtest with next-bar-open execution, CNC charges, and slippage."""
    strategy_name = strategy if isinstance(strategy, str) else getattr(strategy, "__name__", "custom")
    strategy_fn = get_strategy_fn(strategy) if isinstance(strategy, str) else strategy
    sym = symbol.upper().strip()
    period = f"{start}..{end}"

    df = data.copy() if data is not None else load_market_data(sym, (start, end), base_dir=base_dir)
    if df.empty or len(df) < 2:
        return BacktestResult(
            strategy_name=strategy_name,
            symbol=sym,
            period=period,
            total_trades=0,
            win_rate=0.0,
            gross_pnl=0.0,
            net_pnl=0.0,
            max_drawdown=0.0,
            sharpe_ratio=0.0,
            avg_holding_days=0.0,
            equity_curve=[round(capital, 2)],
            trades=[],
        )

    if "timestamp" in df.columns:
        df = df.sort_values("timestamp").drop_duplicates(subset=["timestamp"]).reset_index(drop=True)

    signals = strategy_fn(df)
    sig_by_date: dict[str, Signal] = {}
    for sig in signals:
        sig_by_date[sig.date] = sig

    cash = float(capital)
    qty = 0
    entry_price = 0.0
    entry_date = ""
    slip_rate = slippage_bps / 10_000.0
    trades: list[dict[str, Any]] = []
    equity_curve: list[float] = [round(cash, 2)]

    pending_signal: Signal | None = None
    for i in range(len(df)):
        row = df.iloc[i]
        bar_date = str(row["timestamp"])[:10] if "timestamp" in df.columns else str(i)
        open_p = float(row["open"])
        close_p = float(row["close"])

        # Execute pending signal at today's open (next-bar open after signal)
        if pending_signal is not None:
            if pending_signal.direction == "BUY" and qty == 0 and open_p > 0:
                exec_price = open_p * (1.0 + slip_rate)
                afford_qty = int(cash // (exec_price * 1.002))
                if afford_qty > 0:
                    qty = afford_qty
                    cash -= qty * exec_price
                    entry_price = exec_price
                    entry_date = bar_date
            elif pending_signal.direction == "SELL" and qty > 0:
                exec_price = open_p * (1.0 - slip_rate)
                buy_val = qty * entry_price
                sell_val = qty * exec_price
                charges = calculate_cnc_charges(buy_val, sell_val)
                gross = sell_val - buy_val
                net = gross - charges
                cash += sell_val - charges
                trades.append(
                    {
                        "symbol": sym,
                        "entry_date": entry_date,
                        "exit_date": bar_date,
                        "qty": qty,
                        "entry_price": round(entry_price, 4),
                        "exit_price": round(exec_price, 4),
                        "gross_pnl": round(gross, 4),
                        "charges": charges,
                        "net_pnl": round(net, 4),
                        "reason": pending_signal.reason,
                    }
                )
                qty = 0
                entry_price = 0.0
                entry_date = ""
            pending_signal = None

        # Mark to market
        equity_curve.append(round(cash + qty * close_p, 2))

        if bar_date in sig_by_date:
            pending_signal = sig_by_date[bar_date]

    # Close any open position at the final bar's close
    if qty > 0:
        last_row = df.iloc[-1]
        last_date = str(last_row["timestamp"])[:10] if "timestamp" in df.columns else str(len(df) - 1)
        exec_price = float(last_row["close"]) * (1.0 - slip_rate)
        buy_val = qty * entry_price
        sell_val = qty * exec_price
        charges = calculate_cnc_charges(buy_val, sell_val)
        gross = sell_val - buy_val
        net = gross - charges
        cash += sell_val - charges
        trades.append(
            {
                "symbol": sym,
                "entry_date": entry_date,
                "exit_date": last_date,
                "qty": qty,
                "entry_price": round(entry_price, 4),
                "exit_price": round(exec_price, 4),
                "gross_pnl": round(gross, 4),
                "charges": charges,
                "net_pnl": round(net, 4),
                "reason": "end_of_window_close",
            }
        )
        equity_curve[-1] = round(cash, 2)

    eq_arr = np.asarray(equity_curve, dtype=float)
    peaks = np.maximum.accumulate(eq_arr)
    drawdowns = (peaks - eq_arr) / np.where(peaks > 0, peaks, 1.0)
    max_dd = round(float(np.max(drawdowns)), 4)

    rets = np.diff(eq_arr) / np.where(eq_arr[:-1] > 0, eq_arr[:-1], 1.0)
    if len(rets) > 1 and float(np.std(rets, ddof=1)) > 1e-12:
        sharpe = round((float(np.mean(rets)) / float(np.std(rets, ddof=1))) * math.sqrt(252), 4)
    else:
        sharpe = 0.0

    gross_total = round(sum(t["gross_pnl"] for t in trades), 4)
    net_total = round(sum(t["net_pnl"] for t in trades), 4)
    wins = sum(1 for t in trades if t["net_pnl"] > 0)
    win_rate = round(wins / len(trades), 4) if trades else 0.0

    hold_days: list[int] = []
    for t in trades:
        try:
            d0 = date.fromisoformat(t["entry_date"][:10])
            d1 = date.fromisoformat(t["exit_date"][:10])
            hold_days.append(max(0, (d1 - d0).days))
        except ValueError:
            pass
    avg_hold = round(sum(hold_days) / len(hold_days), 2) if hold_days else 0.0

    return BacktestResult(
        strategy_name=strategy_name,
        symbol=sym,
        period=period,
        total_trades=len(trades),
        win_rate=win_rate,
        gross_pnl=gross_total,
        net_pnl=net_total,
        max_drawdown=max_dd,
        sharpe_ratio=sharpe,
        avg_holding_days=avg_hold,
        equity_curve=equity_curve,
        trades=trades,
    )
