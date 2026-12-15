"""Tests for WatchlistManager, watchlist_analyzer, CLI watchlist, and API endpoints."""

from __future__ import annotations

from datetime import date, timedelta
from pathlib import Path

from fastapi.testclient import TestClient

from src.agents.market_trend.watchlist_analyzer import analyze_watchlist
from src.api.app import create_app
from src.config import Settings
from src.core.watchlist import WatchlistManager
from src.data_ingestion.storage import save_market_data


def _sample_candles(start_price: float = 100.0, days: int = 60, trend: float = 1.2) -> list[dict]:
    start = date(2026, 10, 1)
    rows: list[dict] = []
    price = start_price
    for i in range(days):
        d = (start + timedelta(days=i)).isoformat()
        price = max(10.0, price + trend)
        vol = 50000 if i < days - 1 else 250000
        rows.append(
            {
                "timestamp": d,
                "open": round(price - 0.5, 2),
                "high": round(price + 2.0, 2),
                "low": round(price - 1.5, 2),
                "close": round(price, 2),
                "volume": vol,
            }
        )
    return rows


def test_watchlist_yaml_load_add_remove(tmp_path: Path) -> None:
    yaml_path = tmp_path / "watchlist.yaml"
    mgr = WatchlistManager(yaml_path=yaml_path)

    assert mgr.get_watchlist() == []

    added = mgr.add_to_watchlist(
        symbol="reliance",
        token="2885",
        sector="energy",
        reason="Top screener pick",
    )
    assert added.symbol == "RELIANCE"
    assert added.sector == "ENERGY"

    mgr.add_to_watchlist(symbol="HDFCBANK", token="1333", sector="BANKING", reason="Leader")
    mgr2 = WatchlistManager(yaml_path=yaml_path)
    items = mgr2.get_watchlist()
    assert len(items) == 2
    assert len(mgr2.get_by_sector("ENERGY")) == 1

    assert mgr2.remove_from_watchlist("RELIANCE") is True
    assert mgr2.remove_from_watchlist("NONEXISTENT") is False
    assert [it.symbol for it in mgr2.get_watchlist()] == ["HDFCBANK"]


def test_watchlist_analyzer_with_mock_data(tmp_path: Path) -> None:
    yaml_path = tmp_path / "watchlist.yaml"
    raw_dir = tmp_path / "raw" / "market"
    proc_dir = tmp_path / "processed" / "watchlist"

    mgr = WatchlistManager(yaml_path=yaml_path)
    mgr.add_to_watchlist(symbol="TMCV", token="1001", sector="AUTO", reason="Momentum")
    mgr.add_to_watchlist(symbol="PAYTM", token="1002", sector="FINTECH", reason="Mean rev")

    save_market_data("TMCV", "2026-12-20", _sample_candles(100.0, 60, 1.5), base_dir=raw_dir)
    save_market_data("PAYTM", "2026-12-20", _sample_candles(200.0, 60, -0.8), base_dir=raw_dir)

    report = analyze_watchlist(
        watchlist_path=yaml_path,
        raw_market_dir=raw_dir,
        processed_watchlist_dir=proc_dir,
        target_date="2026-12-20",
        lookback_days=120,
    )

    assert report["total_watchlist"] == 2
    assert report["analyzed_count"] == 2
    assert len(report["stocks"]) == 2
    assert "TMCV" in report["unusual_volume"]
    assert (proc_dir / "latest.json").exists()


def test_watchlist_api_endpoints(tmp_path: Path, monkeypatch) -> None:
    monkeypatch.chdir(tmp_path)
    (tmp_path / "config").mkdir(parents=True, exist_ok=True)
    mgr = WatchlistManager(yaml_path=tmp_path / "config" / "watchlist.yaml")
    mgr.add_to_watchlist("ANGELONE", token="324", sector="FINANCIALS", reason="High ATR")

    app = create_app(Settings(data_dir=tmp_path / "data"))
    client = TestClient(app)

    res = client.get("/api/watchlist")
    assert res.status_code == 200
    assert res.json()["count"] == 1

    res_add = client.post(
        "/api/watchlist/add",
        json={"symbol": "MCX", "token": "31181", "sector": "FINANCIALS", "reason": "Test"},
    )
    assert res_add.status_code == 200
    assert res_add.json()["item"]["symbol"] == "MCX"

    res_del = client.delete("/api/watchlist/MCX")
    assert res_del.status_code == 200
    assert res_del.json()["status"] == "removed"
