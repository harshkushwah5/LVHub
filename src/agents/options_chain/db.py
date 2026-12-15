"""SQLite persistence layer for the Options Chain Agent (`data/options_chain.db`)."""

from __future__ import annotations

import json
import sqlite3
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

from src.agents.options_chain.models import OptionsSignal, OptionsSnapshot


class OptionsChainDB:
    """Manages snapshots, signals, trades, and performance tables in SQLite."""

    def __init__(self, db_path: str | Path = Path("data/options_chain.db")) -> None:
        self.db_path = Path(db_path)
        self.db_path.parent.mkdir(parents=True, exist_ok=True)
        self._init_schema()

    def _connect(self) -> sqlite3.Connection:
        conn = sqlite3.connect(self.db_path)
        conn.row_factory = sqlite3.Row
        return conn

    def _init_schema(self) -> None:
        with self._connect() as conn:
            conn.executescript(
                """
                CREATE TABLE IF NOT EXISTS snapshots (
                    id INTEGER PRIMARY KEY AUTOINCREMENT,
                    timestamp TEXT NOT NULL,
                    expiry TEXT NOT NULL,
                    nifty_spot REAL NOT NULL,
                    pcr REAL NOT NULL,
                    max_pain REAL NOT NULL,
                    iv_percentile REAL NOT NULL,
                    avg_iv REAL NOT NULL DEFAULT 0.0,
                    total_ce_oi INTEGER NOT NULL,
                    total_pe_oi INTEGER NOT NULL,
                    top_oi_strikes_json TEXT NOT NULL
                );

                CREATE TABLE IF NOT EXISTS signals (
                    id INTEGER PRIMARY KEY AUTOINCREMENT,
                    timestamp TEXT NOT NULL,
                    direction TEXT NOT NULL,
                    confidence REAL NOT NULL,
                    strike REAL NOT NULL,
                    expiry TEXT NOT NULL,
                    premium REAL NOT NULL,
                    lot_size INTEGER NOT NULL,
                    stop_loss REAL NOT NULL,
                    reason TEXT NOT NULL,
                    context_json TEXT NOT NULL
                );

                CREATE TABLE IF NOT EXISTS trades (
                    id INTEGER PRIMARY KEY AUTOINCREMENT,
                    signal_id INTEGER,
                    symbol TEXT NOT NULL,
                    strike REAL NOT NULL,
                    expiry TEXT NOT NULL,
                    option_type TEXT NOT NULL,
                    entry_price REAL NOT NULL,
                    exit_price REAL,
                    qty INTEGER NOT NULL,
                    pnl REAL,
                    status TEXT NOT NULL DEFAULT 'OPEN',
                    entry_time TEXT NOT NULL,
                    exit_time TEXT
                );

                CREATE TABLE IF NOT EXISTS performance (
                    id INTEGER PRIMARY KEY AUTOINCREMENT,
                    date TEXT NOT NULL UNIQUE,
                    total_trades INTEGER NOT NULL DEFAULT 0,
                    win_rate REAL NOT NULL DEFAULT 0.0,
                    net_pnl REAL NOT NULL DEFAULT 0.0,
                    max_drawdown REAL NOT NULL DEFAULT 0.0,
                    updated_at TEXT NOT NULL
                );
                """
            )

    def save_snapshot(
        self,
        snapshot: OptionsSnapshot,
        expiry: str = "",
        avg_iv: float = 0.0,
    ) -> int:
        """Store snapshot summary (aggregates + top 10 OI strikes) and return row ID."""
        top_oi = sorted(snapshot.strikes, key=lambda s: s.oi, reverse=True)[:10]
        top_oi_payload = [
            {
                "symbol": s.symbol,
                "strike": s.strike,
                "option_type": s.option_type,
                "oi": s.oi,
                "ltp": s.ltp,
                "iv": s.iv,
                "volume": s.volume,
            }
            for s in top_oi
        ]
        with self._connect() as conn:
            cur = conn.execute(
                """
                INSERT INTO snapshots (
                    timestamp, expiry, nifty_spot, pcr, max_pain,
                    iv_percentile, avg_iv, total_ce_oi, total_pe_oi, top_oi_strikes_json
                )
                VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
                """,
                (
                    snapshot.timestamp.isoformat(),
                    expiry,
                    snapshot.nifty_spot,
                    snapshot.pcr,
                    snapshot.max_pain,
                    snapshot.iv_percentile,
                    avg_iv,
                    snapshot.total_ce_oi,
                    snapshot.total_pe_oi,
                    json.dumps(top_oi_payload),
                ),
            )
            return int(cur.lastrowid or 0)

    def get_recent_ivs(self, limit: int = 20) -> list[float]:
        """Return up to `limit` most recent avg_iv values (newest first)."""
        with self._connect() as conn:
            rows = conn.execute(
                "SELECT avg_iv FROM snapshots ORDER BY id DESC LIMIT ?",
                (limit,),
            ).fetchall()
        return [float(r["avg_iv"]) for r in rows if float(r["avg_iv"]) > 0.0]

    def get_recent_snapshots(self, limit: int = 20) -> list[dict[str, Any]]:
        """Return recent snapshot summary rows."""
        with self._connect() as conn:
            rows = conn.execute(
                "SELECT * FROM snapshots ORDER BY id DESC LIMIT ?",
                (limit,),
            ).fetchall()
        out: list[dict[str, Any]] = []
        for row in rows:
            item = dict(row)
            item["top_oi_strikes"] = json.loads(item.pop("top_oi_strikes_json", "[]"))
            out.append(item)
        return out

    def save_signal(self, signal: OptionsSignal, context: dict[str, Any] | None = None) -> int:
        """Persist an OptionsSignal with full JSON context."""
        with self._connect() as conn:
            cur = conn.execute(
                """
                INSERT INTO signals (
                    timestamp, direction, confidence, strike, expiry,
                    premium, lot_size, stop_loss, reason, context_json
                )
                VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
                """,
                (
                    signal.timestamp.isoformat(),
                    signal.direction,
                    signal.confidence,
                    signal.strike,
                    signal.expiry,
                    signal.premium,
                    signal.lot_size,
                    signal.stop_loss,
                    signal.reason,
                    json.dumps(context or {}, default=str),
                ),
            )
            return int(cur.lastrowid or 0)

    def get_recent_signals(self, limit: int = 20) -> list[dict[str, Any]]:
        """Return recent signal rows with parsed context."""
        with self._connect() as conn:
            rows = conn.execute(
                "SELECT * FROM signals ORDER BY id DESC LIMIT ?",
                (limit,),
            ).fetchall()
        out: list[dict[str, Any]] = []
        for row in rows:
            item = dict(row)
            item["context"] = json.loads(item.pop("context_json", "{}"))
            out.append(item)
        return out

    def upsert_performance(
        self,
        date_str: str,
        total_trades: int,
        win_rate: float,
        net_pnl: float,
        max_drawdown: float,
    ) -> None:
        """Insert or update daily options shadow performance summary."""
        now_iso = datetime.now(UTC).isoformat()
        with self._connect() as conn:
            conn.execute(
                """
                INSERT INTO performance (date, total_trades, win_rate, net_pnl, max_drawdown, updated_at)
                VALUES (?, ?, ?, ?, ?, ?)
                ON CONFLICT(date) DO UPDATE SET
                    total_trades = excluded.total_trades,
                    win_rate = excluded.win_rate,
                    net_pnl = excluded.net_pnl,
                    max_drawdown = excluded.max_drawdown,
                    updated_at = excluded.updated_at
                """,
                (date_str, total_trades, win_rate, net_pnl, max_drawdown, now_iso),
            )
