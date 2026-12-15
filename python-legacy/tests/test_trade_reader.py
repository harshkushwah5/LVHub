"""Tests for read-only TradeReader (recent trades, stats, open positions, missing/locked DB)."""

from __future__ import annotations

import sqlite3
from datetime import UTC, datetime, timedelta
from pathlib import Path

from src.feedback.trade_reader import TradeReader


def _create_sample_trades_db(db_path: Path) -> None:
    now = datetime.now(UTC)
    t1_in = (now - timedelta(days=2, hours=2)).isoformat()
    t1_out = (now - timedelta(days=2)).isoformat()
    t2_in = (now - timedelta(days=1, hours=3)).isoformat()
    t2_out = (now - timedelta(days=1)).isoformat()
    t3_in = (now - timedelta(hours=1)).isoformat()
    old_in = (now - timedelta(days=45)).isoformat()

    with sqlite3.connect(db_path) as conn:
        conn.execute(
            """
            CREATE TABLE trades (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                mode TEXT,
                symbol TEXT,
                side TEXT,
                qty REAL,
                entry_price REAL,
                exit_price REAL,
                gross_pnl REAL,
                charges REAL,
                net_pnl REAL,
                status TEXT,
                entry_time TEXT,
                exit_time TEXT
            )
            """
        )
        conn.executemany(
            """
            INSERT INTO trades
                (mode, symbol, side, qty, entry_price, exit_price, gross_pnl, charges, net_pnl, status, entry_time, exit_time)
            VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
            """,
            [
                (
                    "ema_cross",
                    "RELIANCE",
                    "BUY",
                    10,
                    2500.0,
                    2550.0,
                    500.0,
                    20.0,
                    480.0,
                    "closed",
                    t1_in,
                    t1_out,
                ),
                ("donchian", "TCS", "BUY", 5, 4000.0, 3960.0, -200.0, 15.0, -215.0, "closed", t2_in, t2_out),
                ("ema_cross", "INFY", "BUY", 10, 1800.0, 0.0, 0.0, 0.0, 0.0, "open", t3_in, None),
                ("ema_cross", "SBIN", "BUY", 20, 800.0, 810.0, 200.0, 10.0, 190.0, "closed", old_in, old_in),
            ],
        )


def test_trade_reader_reads_recent_stats_and_open_positions(tmp_path: Path) -> None:
    db_path = tmp_path / "trades.db"
    _create_sample_trades_db(db_path)

    reader = TradeReader(db_path)
    recent_7d = reader.get_recent_trades(days=7)
    assert len(recent_7d) == 3  # excludes 45-day-old trade

    open_pos = reader.get_open_positions()
    assert len(open_pos) == 1
    assert open_pos[0]["symbol"] == "INFY"

    stats = reader.get_trade_stats(days=30)
    assert stats["total_trades"] == 2
    assert stats["win_rate"] == 0.5
    assert stats["gross_pnl"] == 300.0
    assert stats["charges"] == 35.0
    assert stats["net_pnl"] == 265.0
    assert stats["max_drawdown"] == 215.0


def test_trade_reader_handles_missing_and_schema_changed_db(tmp_path: Path) -> None:
    missing_reader = TradeReader(tmp_path / "does_not_exist.db")
    assert missing_reader.get_recent_trades() == []
    assert missing_reader.get_open_positions() == []
    assert missing_reader.get_trade_stats()["total_trades"] == 0

    empty_db = tmp_path / "empty.db"
    with sqlite3.connect(empty_db) as conn:
        conn.execute("CREATE TABLE other_table (id INTEGER PRIMARY KEY)")
    schema_reader = TradeReader(empty_db)
    assert schema_reader.get_recent_trades() == []
    assert schema_reader.get_open_positions() == []
