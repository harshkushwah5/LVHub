"""Tests for PortfolioAnalyzer and /api/portfolio endpoint."""

from __future__ import annotations

import json
import sqlite3
from pathlib import Path

from fastapi.testclient import TestClient

from src.api.app import create_app
from src.config import Settings
from src.core.watchlist import WatchlistManager
from src.data_ingestion.storage import save_market_data
from src.feedback.portfolio import PortfolioAnalyzer


def _create_mock_trades_db(db_path: Path) -> None:
    db_path.parent.mkdir(parents=True, exist_ok=True)
    with sqlite3.connect(db_path) as conn:
        conn.execute(
            """
            CREATE TABLE trades (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                symbol TEXT NOT NULL,
                side TEXT NOT NULL,
                qty REAL NOT NULL,
                entry_price REAL NOT NULL,
                exit_price REAL,
                pnl REAL,
                charges REAL,
                strategy TEXT,
                entry_time TEXT,
                exit_time TEXT,
                status TEXT
            )
            """
        )
        conn.execute(
            """
            INSERT INTO trades (symbol, side, qty, entry_price, exit_price, pnl, charges, strategy, entry_time, status)
            VALUES
                ('ANGELONE', 'BUY', 10, 2500.0, NULL, 0.0, 0.0, 'EMA', '2026-12-20T09:30:00', 'OPEN'),
                ('MCX', 'BUY', 5, 4000.0, NULL, 0.0, 0.0, 'EMA', '2026-12-20T10:00:00', 'OPEN'),
                ('TMCV', 'BUY', 20, 500.0, NULL, 0.0, 0.0, 'ATR', '2026-12-20T10:15:00', 'OPEN')
            """
        )


def test_portfolio_summary_and_sector_exposure(tmp_path: Path) -> None:
    trades_db = tmp_path / "trades.db"
    _create_mock_trades_db(trades_db)

    wl_path = tmp_path / "watchlist.yaml"
    mgr = WatchlistManager(yaml_path=wl_path)
    mgr.add_to_watchlist("ANGELONE", token="324", sector="FINANCIALS", reason="Watch")
    mgr.add_to_watchlist("MCX", token="31181", sector="FINANCIALS", reason="Watch")
    mgr.add_to_watchlist("TMCV", token="1001", sector="AUTO", reason="Watch")

    raw_dir = tmp_path / "raw" / "market"
    save_market_data(
        "ANGELONE",
        "2026-12-20",
        [
            {
                "timestamp": "2026-12-20",
                "open": 2550,
                "high": 2650,
                "low": 2540,
                "close": 2600.0,
                "volume": 10000,
            }
        ],
        base_dir=raw_dir,
    )
    save_market_data(
        "MCX",
        "2026-12-20",
        [
            {
                "timestamp": "2026-12-20",
                "open": 4100,
                "high": 4250,
                "low": 4050,
                "close": 4200.0,
                "volume": 10000,
            }
        ],
        base_dir=raw_dir,
    )
    save_market_data(
        "TMCV",
        "2026-12-20",
        [{"timestamp": "2026-12-20", "open": 495, "high": 505, "low": 485, "close": 490.0, "volume": 10000}],
        base_dir=raw_dir,
    )

    trends_dir = tmp_path / "processed" / "trends"
    trends_dir.mkdir(parents=True, exist_ok=True)
    (trends_dir / "2026-12-20.json").write_text(
        json.dumps(
            {
                "reports": {
                    "ANGELONE": {"trend": "BULLISH"},
                    "MCX": {"trend": "BULLISH"},
                    "TMCV": {"trend": "BEARISH"},
                }
            }
        ),
        encoding="utf-8",
    )

    analyzer = PortfolioAnalyzer(
        lvtrade_db_path=trades_db,
        watchlist_path=wl_path,
        raw_market_dir=raw_dir,
        processed_trends_dir=trends_dir,
    )
    summary = analyzer.get_portfolio_summary()

    assert summary["position_count"] == 3
    assert summary["total_invested"] == 55000.0
    assert summary["current_value"] == 56800.0
    assert summary["unrealized_pnl"] == 1800.0
    assert "FINANCIALS" in summary["sector_exposure_pct"]
    assert "AUTO" in summary["sector_exposure_pct"]
    assert round(sum(summary["sector_exposure_pct"].values()), 1) == 100.0
    assert len(summary["risk_warnings"]) >= 1


def test_portfolio_api_endpoint(tmp_path: Path, monkeypatch) -> None:
    monkeypatch.chdir(tmp_path)
    (tmp_path / "config").mkdir(parents=True, exist_ok=True)
    WatchlistManager(yaml_path=tmp_path / "config" / "watchlist.yaml")
    trades_db = tmp_path / "trades.db"
    _create_mock_trades_db(trades_db)

    app = create_app(Settings(data_dir=tmp_path / "data", lvtrade_db_path=trades_db))
    client = TestClient(app)

    res = client.get("/api/portfolio")
    assert res.status_code == 200
    body = res.json()
    assert body["position_count"] == 3
