"""Tests for Day 13 Dashboard HTML, /api/* endpoints, /api/brief/run, and CSV exports."""

from __future__ import annotations

import json
from datetime import date, timedelta
from pathlib import Path

from fastapi.testclient import TestClient

from src.api.app import create_app
from src.config import Settings
from src.data_ingestion.storage import save_market_data, save_news_data
from src.messaging.event_bus import InMemoryEventBus


def _seed_day13_data(tmp_path: Path) -> Settings:
    data_dir = tmp_path / "data"
    raw_dir = data_dir / "raw"
    proc_dir = data_dir / "processed"

    end_d = date(2026, 12, 15)
    start_d = end_d - timedelta(days=64)
    candles = []
    for i in range(65):
        d = (start_d + timedelta(days=i)).isoformat()
        c = 24000.0 + i * 20.0
        candles.append(
            {
                "timestamp": f"{d}T15:30:00+05:30",
                "open": c - 10.0,
                "high": c + 20.0,
                "low": c - 20.0,
                "close": c,
                "volume": 100000,
            }
        )
    save_market_data("NIFTY", "2026-12-15", candles, base_dir=raw_dir / "market")
    save_news_data(
        "2026-12-15",
        [
            {
                "title": "NIFTY rally continues on FII inflows",
                "summary": "NSE indices gain.",
                "source": "et.com",
            }
        ],
        base_dir=raw_dir / "news",
    )

    trends_dir = proc_dir / "trends"
    trends_dir.mkdir(parents=True, exist_ok=True)
    (trends_dir / "2026-12-15.json").write_text(
        json.dumps(
            {
                "date": "2026-12-15",
                "reports": {
                    "NIFTY": {
                        "symbol": "NIFTY",
                        "date": "2026-12-15",
                        "trend": "BULLISH",
                        "confidence": 82,
                        "ema20": 24800.0,
                        "ema50": 24500.0,
                        "rsi14": 63.0,
                        "atr14": 110.0,
                        "adx14": 26.0,
                        "macd_histogram": 15.0,
                    }
                },
            }
        ),
        encoding="utf-8",
    )

    sent_dir = proc_dir / "sentiment"
    sent_dir.mkdir(parents=True, exist_ok=True)
    (sent_dir / "2026-12-15.json").write_text(
        json.dumps(
            {
                "date": "2026-12-15",
                "report": {
                    "date": "2026-12-15",
                    "overall_sentiment": "POSITIVE",
                    "overall_score": 0.65,
                    "article_count": 3,
                    "top_bullish": [{"title": "NIFTY rally", "score": 0.7, "source": "et.com"}],
                    "top_bearish": [],
                    "sector_sentiment": {"BROAD_MARKET": 0.65},
                    "vs_yesterday": "IMPROVING",
                },
            }
        ),
        encoding="utf-8",
    )

    return Settings(
        app_env="development",
        data_dir=data_dir,
        raw_data_dir=raw_dir,
        processed_data_dir=proc_dir,
        lvhub_db_path=tmp_path / "lvhub.db",
        lvtrade_db_path=tmp_path / "missing_trades.db",
        feedback_db_path=proc_dir / "feedback" / "feedback.db",
    )


def test_dashboard_html_static_and_all_api_endpoints(tmp_path: Path, monkeypatch) -> None:
    cfg = _seed_day13_data(tmp_path)
    app = create_app(settings=cfg, event_bus=InMemoryEventBus())
    client = TestClient(app)

    # Dashboard HTML + static CSS
    home = client.get("/")
    assert home.status_code == 200
    assert "LVHub Research Dashboard" in home.text
    assert "Chart" in home.text

    css = client.get("/static/style.css")
    assert css.status_code == 200
    assert "--bg" in css.text

    # System
    assert client.get("/api/health").status_code == 200
    assert client.get("/api/status").status_code == 200

    # Trend & Sentiment
    t_latest = client.get("/api/trend/latest")
    assert t_latest.status_code == 200
    assert t_latest.json()["report"]["trend"] == "BULLISH"
    assert len(client.get("/api/trend/history?days=7").json()["history"]) == 1

    s_latest = client.get("/api/sentiment/latest")
    assert s_latest.status_code == 200
    assert s_latest.json()["report"]["overall_sentiment"] == "POSITIVE"
    assert len(client.get("/api/sentiment/history?days=7").json()["history"]) == 1

    # Mock data pipeline inside ResearchManagerV2 so POST /api/brief/run doesn't hit external network
    async def _no_net_pipeline(**kwargs):
        return {"status": "success", "errors": []}

    monkeypatch.setattr("src.manager.manager.run_daily_pipeline", _no_net_pipeline)

    run_resp = client.post("/api/brief/run?symbol=NIFTY")
    assert run_resp.status_code == 200
    run_data = run_resp.json()
    assert run_data["brief"]["trend"]["symbol"] == "NIFTY"
    assert run_data["gate_result"]["gate1_passed"] is True

    # Brief & Gate endpoints after run
    assert client.get("/api/brief/latest").json()["date"]
    assert len(client.get("/api/brief/history?days=7").json()["history"]) >= 1
    assert client.get("/api/gate/status").json()["gate2_status"] == "PENDING_HUMAN_APPROVAL"

    approve_resp = client.post("/api/gate/approve")
    assert approve_resp.status_code == 200
    assert approve_resp.json()["gate2_status"] == "APPROVED"

    # CSV Exports
    for exp_type in ("trend", "sentiment", "feedback"):
        csv_resp = client.get(f"/api/export/csv?type={exp_type}&days=30")
        assert csv_resp.status_code == 200
        assert "text/csv" in csv_resp.headers["content-type"]
        assert len(csv_resp.text.splitlines()) >= 1
