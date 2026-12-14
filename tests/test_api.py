"""Integration tests for the FastAPI research insights API."""

from __future__ import annotations

from datetime import datetime, timezone

from fastapi.testclient import TestClient

from src.api.app import create_app
from src.config import Settings
from src.data_ingestion.market_loader import generate_synthetic_ohlcv, generate_synthetic_trades
from src.messaging.event_bus import InMemoryEventBus


def test_api_end_to_end_flow() -> None:
    bus = InMemoryEventBus()
    app = create_app(settings=Settings(app_env="development"), event_bus=bus)
    client = TestClient(app)

    health = client.get("/health")
    assert health.status_code == 200
    assert health.json()["status"] == "ok"

    ready = client.get("/ready")
    assert ready.status_code == 200
    assert ready.json()["ready"] is True

    bars = [bar.model_dump(mode="json") for bar in generate_synthetic_ohlcv(n_bars=50, drift=0.004)]
    trend_resp = client.post(
        "/api/v1/research/trend",
        json={"symbol": "BTCUSDT", "timeframe": "1h", "bars": bars},
    )
    assert trend_resp.status_code == 200
    assert trend_resp.json()["payload"]["symbol"] == "BTCUSDT"

    risk_resp = client.post(
        "/api/v1/research/risk-sizing",
        json={
            "symbol": "BTCUSDT",
            "portfolio_equity": 50000.0,
            "entry_price": 60000.0,
            "stop_loss_price": 57000.0,
            "returns": [-0.04, -0.02, 0.01, 0.02, -0.01] * 6,
            "win_rate_estimate": 0.55,
            "reward_to_risk_ratio": 1.8,
        },
    )
    assert risk_resp.status_code == 200
    assert "recommended_notional" in risk_resp.json()["payload"]

    sent_resp = client.post(
        "/api/v1/research/sentiment",
        json={
            "symbol": "BTCUSDT",
            "items": [
                {
                    "source": "news",
                    "title": "Strong ETF inflows drive bullish rally",
                    "published_at": datetime.now(timezone.utc).isoformat(),
                    "author_credibility": 0.9,
                }
            ],
        },
    )
    assert sent_resp.status_code == 200
    assert sent_resp.json()["payload"]["label"] == "positive"

    port_resp = client.post(
        "/api/v1/research/portfolio/optimize",
        json={
            "symbols": ["BTCUSDT", "ETHUSDT"],
            "returns_matrix": {
                "BTCUSDT": [0.01, -0.004, 0.007, 0.002] * 6,
                "ETHUSDT": [0.012, -0.006, 0.009, 0.001] * 6,
            },
        },
    )
    assert port_resp.status_code == 200
    assert abs(sum(port_resp.json()["payload"]["target_weights"].values()) - 1.0) < 1e-2

    trades = [t.model_dump(mode="json") for t in generate_synthetic_trades(n_trades=12)]
    mining_resp = client.post(
        "/api/v1/research/mining/trades",
        json={"strategy_id": "momentum-v1", "trades": trades},
    )
    assert mining_resp.status_code == 200
    assert mining_resp.json()["payload"]["total_trades"] == 12

    evt_resp = client.post(
        "/api/v1/events/market",
        json={
            "event_type": "volatility_spike",
            "symbol": "BTCUSDT",
            "severity": "critical",
            "price": 61200.0,
            "realized_move_pct": -0.065,
        },
    )
    assert evt_resp.status_code == 200
    assert evt_resp.json()["accepted"] is True
    assert "recompute_risk_limits" in evt_resp.json()["triggered_actions"]

    stats_resp = client.get("/api/v1/events/stats")
    assert stats_resp.status_code == 200
    assert stats_resp.json()["published_count"] >= 4


def test_production_api_key_enforcement() -> None:
    app = create_app(
        settings=Settings(app_env="production", bot_shared_api_key="top-secret-key"),
        event_bus=InMemoryEventBus(),
    )
    client = TestClient(app)

    unauth = client.get("/api/v1/events/stats")
    assert unauth.status_code == 401

    auth = client.get("/api/v1/events/stats", headers={"X-API-Key": "top-secret-key"})
    assert auth.status_code == 200
