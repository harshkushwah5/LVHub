"""Read-only trade feedback ingester reconciling LVHub recommendations with LVTrade executions."""

from __future__ import annotations

import asyncio
import sqlite3
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

from src.core.shared_core import SharedResearchCore
from src.schemas.multi_agent import ExecutionFeedbackRecord


def _parse_iso(raw: str | None) -> datetime | None:
    if not raw:
        return None
    try:
        dt = datetime.fromisoformat(str(raw).replace("Z", "+00:00"))
        return dt if dt.tzinfo else dt.replace(tzinfo=timezone.utc)
    except ValueError:
        return None


class FeedbackIngester:
    """Passively reads LVTrade executed trades (read-only) and reconciles against recommendations."""

    def __init__(
        self,
        shared_core: SharedResearchCore,
        lvtrade_db_path: str | Path | None = None,
    ) -> None:
        self.shared_core = shared_core
        self.lvtrade_db_path = Path(lvtrade_db_path) if lvtrade_db_path is not None else None

    @staticmethod
    def _read_executed_trades_sync(db_path: Path) -> list[dict[str, Any]]:
        """Open LVTrade SQLite database in read-only mode and extract executed trades."""
        if not db_path.is_file():
            return []
        uri = f"file:{db_path.resolve()}?mode=ro"
        conn = sqlite3.connect(uri, uri=True, timeout=5.0)
        conn.row_factory = sqlite3.Row
        try:
            tables = {
                r[0]
                for r in conn.execute("SELECT name FROM sqlite_master WHERE type='table'").fetchall()
            }
            if "trades" not in tables:
                return []
            rows = conn.execute("SELECT * FROM trades ORDER BY id DESC").fetchall()
            trades: list[dict[str, Any]] = []
            for row in rows:
                d = {k.lower(): row[k] for k in row.keys()}
                entry_price = float(d.get("entry_price") or 0.0)
                if entry_price <= 0.0:
                    continue
                trades.append(
                    {
                        "recommendation_id": d.get("recommendation_id"),
                        "symbol": str(d.get("symbol") or "").upper(),
                        "strategy_name": str(
                            d.get("strategy_id") or d.get("strategy") or d.get("mode") or "default"
                        ),
                        "qty": float(d.get("qty") or 1.0),
                        "entry_price": entry_price,
                        "exit_price": float(d.get("exit_price") or entry_price),
                        "actual_pnl": float(d.get("net_pnl", d.get("pnl", 0.0)) or 0.0),
                        "entry_time": d.get("entry_time") or d.get("created_at"),
                        "exit_time": d.get("exit_time") or d.get("closed_at"),
                    }
                )
            return trades
        finally:
            conn.close()

    async def read_lvtrade_executed_trades(
        self, db_path: str | Path | None = None
    ) -> list[dict[str, Any]]:
        """Read executed trades from LVTrade DB strictly in read-only mode."""
        resolved = Path(db_path) if db_path is not None else self.lvtrade_db_path
        if resolved is None:
            return []
        return await asyncio.to_thread(self._read_executed_trades_sync, resolved)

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
            actual_exit = float(trade["exit_price"])
            actual_pnl = float(trade["actual_pnl"])
            ref_entry = rec_entry if rec_entry > 0 else actual_entry
            slippage = round(actual_entry - ref_entry, 4)
            slippage_bps = round(((actual_entry - ref_entry) / ref_entry) * 10_000.0, 2) if ref_entry > 0 else 0.0

            exec_dt = _parse_iso(trade.get("entry_time")) or datetime.now(timezone.utc)
            latency_sec = (
                max(0.0, round((exec_dt - rec_time).total_seconds(), 2))
                if rec_time is not None
                else 0.0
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
