"""Read-only trade feedback ingester reconciling LVHub recommendations with LVTrade executions."""

from __future__ import annotations

import asyncio
import json
import sqlite3
from collections import defaultdict
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

from src.core.shared_core import SharedResearchCore
from src.feedback.trade_reader import TradeReader
from src.schemas.multi_agent import ExecutionFeedbackRecord


def _parse_iso(raw: str | None) -> datetime | None:
    if not raw:
        return None
    try:
        dt = datetime.fromisoformat(str(raw).replace("Z", "+00:00"))
        return dt if dt.tzinfo else dt.replace(tzinfo=UTC)
    except ValueError:
        return None


class FeedbackIngester:
    """Passively reads LVTrade executed trades (read-only) and stores daily feedback in LVHub."""

    def __init__(
        self,
        shared_core: SharedResearchCore,
        lvtrade_db_path: str | Path | None = None,
        feedback_db_path: str | Path = Path("data/feedback/feedback.db"),
    ) -> None:
        self.shared_core = shared_core
        self.lvtrade_db_path = Path(lvtrade_db_path) if lvtrade_db_path is not None else None
        self.feedback_db_path = Path(feedback_db_path)
        self.trade_reader = TradeReader(self.lvtrade_db_path) if self.lvtrade_db_path else None

    def _init_feedback_db_sync(self) -> None:
        self.feedback_db_path.parent.mkdir(parents=True, exist_ok=True)
        with sqlite3.connect(str(self.feedback_db_path), timeout=10.0) as conn:
            conn.executescript(
                """
                CREATE TABLE IF NOT EXISTS daily_feedback (
                    id INTEGER PRIMARY KEY AUTOINCREMENT,
                    date TEXT NOT NULL,
                    total_trades INTEGER NOT NULL,
                    fills_accuracy REAL NOT NULL,
                    avg_slippage REAL NOT NULL,
                    charges_impact REAL NOT NULL,
                    predicted_pnl REAL NOT NULL,
                    actual_gross_pnl REAL NOT NULL,
                    actual_net_pnl REAL NOT NULL,
                    payload_json TEXT NOT NULL,
                    created_at TEXT NOT NULL
                );
                CREATE TABLE IF NOT EXISTS strategy_performance (
                    id INTEGER PRIMARY KEY AUTOINCREMENT,
                    date TEXT NOT NULL,
                    strategy_name TEXT NOT NULL,
                    trades INTEGER NOT NULL,
                    win_rate REAL NOT NULL,
                    net_pnl REAL NOT NULL,
                    avg_slippage REAL NOT NULL,
                    created_at TEXT NOT NULL
                );
                """
            )

    async def read_lvtrade_executed_trades(self, db_path: str | Path | None = None) -> list[dict[str, Any]]:
        """Read executed trades from LVTrade DB strictly in read-only mode."""
        reader = TradeReader(db_path) if db_path is not None else self.trade_reader
        if reader is None:
            return []
        rows = await asyncio.to_thread(reader.get_recent_trades, 30)
        return [
            {
                **r,
                "actual_pnl": r["net_pnl"],
            }
            for r in rows
            if r["entry_price"] > 0.0
        ]

    @staticmethod
    def reconcile_recommendations(
        recommendations: list[dict[str, Any]],
        executed_trades: list[dict[str, Any]],
    ) -> list[dict[str, Any]]:
        """Match LVHub recommendations to LVTrade executed trades and compute slippage & latency."""
        reconciled: list[dict[str, Any]] = []
        used_trade_indices: set[int] = set()

        for rec in recommendations:
            rec_id = str(rec.get("recommendation_id") or "")
            sym = str(rec.get("symbol") or "").upper()
            rec_entry = float(rec.get("recommended_entry") or rec.get("entry_price") or 0.0)
            rec_time = _parse_iso(rec.get("recommended_at") or rec.get("created_at"))
            strat = str(rec.get("strategy_name") or "default")

            matched_idx: int | None = None
            for idx, trade in enumerate(executed_trades):
                if idx in used_trade_indices:
                    continue
                if rec_id and trade.get("recommendation_id") == rec_id:
                    matched_idx = idx
                    break
                if trade.get("symbol") == sym:
                    matched_idx = idx
                    break

            if matched_idx is None:
                continue

            used_trade_indices.add(matched_idx)
            trade = executed_trades[matched_idx]
            actual_entry = float(trade["entry_price"])
            actual_exit = float(trade.get("exit_price") or actual_entry)
            actual_pnl = float(trade.get("actual_pnl", trade.get("net_pnl", 0.0)))
            ref_entry = rec_entry if rec_entry > 0 else actual_entry
            slippage = round(actual_entry - ref_entry, 4)
            slippage_bps = (
                round(((actual_entry - ref_entry) / ref_entry) * 10_000.0, 2) if ref_entry > 0 else 0.0
            )

            exec_dt = _parse_iso(trade.get("entry_time")) or datetime.now(UTC)
            latency_sec = (
                max(0.0, round((exec_dt - rec_time).total_seconds(), 2)) if rec_time is not None else 0.0
            )

            reconciled.append(
                {
                    "recommendation_id": rec_id or f"rec-{sym}",
                    "symbol": sym,
                    "strategy_name": strat,
                    "recommended_entry": ref_entry,
                    "actual_entry": actual_entry,
                    "actual_exit": actual_exit,
                    "actual_pnl": actual_pnl,
                    "slippage": slippage,
                    "slippage_bps": slippage_bps,
                    "latency_seconds": latency_sec,
                    "qty": float(trade.get("qty") or 1.0),
                    "status": "executed",
                    "executed_at": exec_dt.isoformat(),
                }
            )
        return reconciled

    async def ingest(
        self,
        recommendations: list[dict[str, Any]],
        db_path: str | Path | None = None,
        executed_trades: list[dict[str, Any]] | None = None,
    ) -> list[dict[str, Any]]:
        """Read LVTrade trades (or use supplied trades), reconcile, and store in LVHub DB."""
        trades = (
            executed_trades
            if executed_trades is not None
            else await self.read_lvtrade_executed_trades(db_path=db_path)
        )
        reconciled = self.reconcile_recommendations(recommendations, trades)
        if reconciled and self.shared_core.has_persistence:
            await self.shared_core.save_recommendation_feedback(reconciled)

        for row in reconciled:
            rec_entry = float(row["recommended_entry"]) or 1.0
            await self.shared_core.record_execution_feedback_async(
                ExecutionFeedbackRecord(
                    recommendation_id=row["recommendation_id"],
                    symbol=row["symbol"],
                    order_status="filled",
                    requested_qty=float(row.get("qty") or 1.0),
                    filled_qty=float(row.get("qty") or 1.0),
                    expected_price=rec_entry,
                    executed_price=float(row["actual_entry"]),
                    slippage_bps=float(row["slippage_bps"]),
                    realized_pnl=float(row["actual_pnl"]),
                )
            )
        return reconciled

    async def ingest_daily_feedback(
        self,
        target_date: str | None = None,
        predicted_pnl_by_symbol: dict[str, float] | None = None,
        expected_entries: dict[str, float] | None = None,
        trades_override: list[dict[str, Any]] | None = None,
    ) -> dict[str, Any]:
        """Pull today's trades from LVTrade trades.db, compute slippage/charges/strategy stats, and store in feedback.db."""
        date_str = target_date or datetime.now(UTC).date().isoformat()
        if trades_override is not None:
            trades = list(trades_override)
        elif self.trade_reader is not None:
            trades = await asyncio.to_thread(self.trade_reader.get_recent_trades, 1)
        else:
            trades = []

        total_trades = len(trades)
        filled_count = sum(
            1 for t in trades if str(t.get("status", "")).lower() not in ("rejected", "cancelled")
        )
        fills_accuracy = round(filled_count / total_trades, 4) if total_trades > 0 else 1.0

        slippages: list[float] = []
        by_strategy: dict[str, list[dict[str, Any]]] = defaultdict(list)
        for t in trades:
            sym = str(t.get("symbol") or "").upper()
            entry = float(t.get("entry_price") or 0.0)
            exp_entry = float((expected_entries or {}).get(sym, entry))
            slip = entry - exp_entry
            slippages.append(slip)
            t_copy = {**t, "_slip": slip}
            by_strategy[str(t.get("strategy_name") or "default")].append(t_copy)

        avg_slippage = round(sum(slippages) / len(slippages), 4) if slippages else 0.0
        gross_pnl = round(sum(float(t.get("gross_pnl", t.get("net_pnl", 0.0))) for t in trades), 4)
        charges = round(sum(float(t.get("charges", 0.0)) for t in trades), 4)
        net_pnl = round(sum(float(t.get("net_pnl", 0.0)) for t in trades), 4)
        charges_impact = round(charges / max(abs(gross_pnl), 1.0), 4) if charges > 0 else 0.0
        predicted_pnl = round(sum((predicted_pnl_by_symbol or {}).values()), 4)

        strategy_stats: dict[str, dict[str, Any]] = {}
        for strat, rows in sorted(by_strategy.items()):
            wins = sum(1 for r in rows if float(r.get("net_pnl", 0.0)) > 0)
            strat_net = sum(float(r.get("net_pnl", 0.0)) for r in rows)
            strat_slip = sum(float(r["_slip"]) for r in rows) / len(rows)
            strategy_stats[strat] = {
                "trades": len(rows),
                "win_rate": round(wins / len(rows), 4),
                "net_pnl": round(strat_net, 4),
                "avg_slippage": round(strat_slip, 4),
            }

        summary = {
            "date": date_str,
            "total_trades": total_trades,
            "fills_accuracy": fills_accuracy,
            "avg_slippage": avg_slippage,
            "charges_impact": charges_impact,
            "predicted_pnl": predicted_pnl,
            "actual_gross_pnl": gross_pnl,
            "actual_net_pnl": net_pnl,
            "pnl_delta": round(net_pnl - predicted_pnl, 4),
            "strategy_performance": strategy_stats,
        }

        def _store() -> None:
            self._init_feedback_db_sync()
            now = datetime.now(UTC).isoformat()
            with sqlite3.connect(str(self.feedback_db_path), timeout=10.0) as conn:
                conn.execute(
                    """
                    INSERT INTO daily_feedback
                        (date, total_trades, fills_accuracy, avg_slippage, charges_impact,
                         predicted_pnl, actual_gross_pnl, actual_net_pnl, payload_json, created_at)
                    VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
                    """,
                    (
                        date_str,
                        total_trades,
                        fills_accuracy,
                        avg_slippage,
                        charges_impact,
                        predicted_pnl,
                        gross_pnl,
                        net_pnl,
                        json.dumps(summary),
                        now,
                    ),
                )
                for strat, s_info in strategy_stats.items():
                    conn.execute(
                        """
                        INSERT INTO strategy_performance
                            (date, strategy_name, trades, win_rate, net_pnl, avg_slippage, created_at)
                        VALUES (?, ?, ?, ?, ?, ?, ?)
                        """,
                        (
                            date_str,
                            strat,
                            s_info["trades"],
                            s_info["win_rate"],
                            s_info["net_pnl"],
                            s_info["avg_slippage"],
                            now,
                        ),
                    )

        await asyncio.to_thread(_store)
        return summary
