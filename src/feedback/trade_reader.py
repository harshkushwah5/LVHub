"""Read-only SQLite reader for LVTrade's trades.db."""

from __future__ import annotations

import math
import sqlite3
from datetime import UTC, datetime, timedelta
from pathlib import Path
from typing import Any

from src.core.logging import get_logger

logger = get_logger("lvhub.trade_reader")


def _parse_dt(raw: Any) -> datetime | None:
    if not raw:
        return None
    try:
        dt = datetime.fromisoformat(str(raw).replace("Z", "+00:00"))
        return dt if dt.tzinfo else dt.replace(tzinfo=UTC)
    except ValueError:
        return None


class TradeReader:
    """Strictly read-only reader for LVTrade's SQLite trades.db."""

    def __init__(self, db_path: str | Path = Path("D:/harsh/Trade tool/trades.db")) -> None:
        self.db_path = Path(db_path)

    def _connect_readonly(self) -> sqlite3.Connection | None:
        if not self.db_path.is_file():
            logger.warning("LVTrade DB not found at %s", self.db_path)
            return None
        try:
            uri = f"file:{self.db_path.resolve()}?mode=ro"
            conn = sqlite3.connect(uri, uri=True, timeout=5.0)
            conn.row_factory = sqlite3.Row
            return conn
        except sqlite3.OperationalError as exc:
            logger.error("Failed opening LVTrade DB read-only (%s): %s", self.db_path, exc)
            return None

    @staticmethod
    def _normalize_row(row: sqlite3.Row) -> dict[str, Any]:
        d = {k.lower(): row[k] for k in row.keys()}
        entry_price = float(d.get("entry_price") or 0.0)
        exit_price = float(d.get("exit_price") or 0.0)
        gross_pnl = float(d.get("gross_pnl", d.get("pnl", 0.0)) or 0.0)
        charges = float(d.get("charges", d.get("fees", 0.0)) or 0.0)
        net_pnl = float(d.get("net_pnl", gross_pnl - charges) or 0.0)
        return {
            "id": d.get("id"),
            "recommendation_id": d.get("recommendation_id"),
            "symbol": str(d.get("symbol") or "").upper(),
            "side": str(d.get("side") or "BUY").upper(),
            "strategy_name": str(
                d.get("strategy_name")
                or d.get("strategy_id")
                or d.get("strategy")
                or d.get("mode")
                or "default"
            ),
            "qty": float(d.get("qty") or 0.0),
            "entry_price": entry_price,
            "exit_price": exit_price,
            "gross_pnl": gross_pnl,
            "charges": charges,
            "net_pnl": net_pnl,
            "status": str(d.get("status") or "").lower(),
            "entry_time": d.get("entry_time") or d.get("created_at"),
            "exit_time": d.get("exit_time") or d.get("closed_at"),
        }

    def get_recent_trades(self, days: int = 7, now: datetime | None = None) -> list[dict[str, Any]]:
        """Return trades from the last `days` days (strictly read-only)."""
        conn = self._connect_readonly()
        if conn is None:
            return []
        cutoff = (now or datetime.now(UTC)) - timedelta(days=days)
        try:
            tables = {
                r[0] for r in conn.execute("SELECT name FROM sqlite_master WHERE type='table'").fetchall()
            }
            if "trades" not in tables:
                return []
            rows = conn.execute("SELECT * FROM trades ORDER BY id DESC").fetchall()
            recent: list[dict[str, Any]] = []
            for row in rows:
                norm = self._normalize_row(row)
                ts = _parse_dt(norm["exit_time"]) or _parse_dt(norm["entry_time"])
                if ts is None or ts >= cutoff:
                    recent.append(norm)
            return recent
        except sqlite3.OperationalError as exc:
            logger.error("Error reading trades table (locked or schema mismatch): %s", exc)
            return []
        finally:
            conn.close()

    def get_open_positions(self) -> list[dict[str, Any]]:
        """Return currently open paper positions from trades.db."""
        conn = self._connect_readonly()
        if conn is None:
            return []
        try:
            tables = {
                r[0] for r in conn.execute("SELECT name FROM sqlite_master WHERE type='table'").fetchall()
            }
            if "trades" not in tables:
                return []
            rows = conn.execute("SELECT * FROM trades ORDER BY id DESC").fetchall()
            open_pos: list[dict[str, Any]] = []
            for row in rows:
                norm = self._normalize_row(row)
                if norm["status"] in ("open", "active") or (not norm["status"] and not norm["exit_time"]):
                    open_pos.append(norm)
            return open_pos
        except sqlite3.OperationalError as exc:
            logger.error("Error reading open positions: %s", exc)
            return []
        finally:
            conn.close()

    def get_trade_stats(self, days: int = 30, now: datetime | None = None) -> dict[str, Any]:
        """Compute win rate, avg P&L, max drawdown, and Sharpe estimate over `days`."""
        trades = self.get_recent_trades(days=days, now=now)
        closed = [t for t in trades if t["status"] not in ("open", "active")]
        if not closed:
            return {
                "total_trades": 0,
                "win_rate": 0.0,
                "avg_pnl": 0.0,
                "gross_pnl": 0.0,
                "charges": 0.0,
                "net_pnl": 0.0,
                "max_drawdown": 0.0,
                "sharpe_estimate": 0.0,
            }

        pnls = [float(t["net_pnl"]) for t in closed]
        gross_total = sum(float(t["gross_pnl"]) for t in closed)
        charges_total = sum(float(t["charges"]) for t in closed)
        net_total = sum(pnls)
        wins = sum(1 for p in pnls if p > 0)
        avg_pnl = net_total / len(pnls)

        cum = 0.0
        peak = 0.0
        max_dd = 0.0
        for p in reversed(pnls):
            cum += p
            peak = max(peak, cum)
            max_dd = max(max_dd, peak - cum)

        if len(pnls) > 1:
            mean_p = avg_pnl
            var = sum((p - mean_p) ** 2 for p in pnls) / (len(pnls) - 1)
            std_p = math.sqrt(var)
            sharpe_est = (mean_p / std_p) * math.sqrt(len(pnls)) if std_p > 1e-9 else 0.0
        else:
            sharpe_est = 0.0

        return {
            "total_trades": len(closed),
            "win_rate": round(wins / len(closed), 4),
            "avg_pnl": round(avg_pnl, 4),
            "gross_pnl": round(gross_total, 4),
            "charges": round(charges_total, 4),
            "net_pnl": round(net_total, 4),
            "max_drawdown": round(max_dd, 4),
            "sharpe_estimate": round(sharpe_est, 4),
        }
