"""Tests for Pydantic integration contracts, serialization, and async event bus."""

from __future__ import annotations

import asyncio
from datetime import datetime, timedelta, timezone

import pytest
from pydantic import ValidationError

from src.messaging.event_bus import InMemoryEventBus
from src.messaging.serializer import MessageSerializer
from src.schemas.contracts import (
    ActionRecommendation,
    InsightEnvelope,
    MarketRegime,
    OHLCVBar,
    SCHEMA_VERSION,
    TrendDirection,
    TrendSignal,
)


def test_ohlcv_validation_rejects_invalid_high_low() -> None:
    now = datetime.now(timezone.utc)
    with pytest.raises(ValidationError):
        OHLCVBar(
            timestamp=now,
            open=100.0,
            high=99.0,
            low=95.0,
            close=98.0,
            volume=10.0,
        )


def test_insight_envelope_ttl_and_schema_version() -> None:
    now = datetime(2026, 1, 1, tzinfo=timezone.utc)
    signal = TrendSignal(
        symbol="BTCUSDT",
        timeframe="1h",
        direction=TrendDirection.BULLISH,
        regime=MarketRegime.BULL_TRENDING,
        action=ActionRecommendation.BUY,
        confidence=0.82,
        momentum_score=0.65,
        ema_fast=102.0,
        ema_slow=100.0,
        rsi_14=62.5,
        realized_volatility=0.35,
    )
    envelope = InsightEnvelope(generated_at=now, ttl_seconds=60, payload=signal)
    assert envelope.schema_version == SCHEMA_VERSION
    assert not envelope.is_expired(now + timedelta(seconds=30))
    assert envelope.is_expired(now + timedelta(seconds=61))


@pytest.mark.parametrize("fmt", ["json", "msgpack"])
def test_message_serializer_roundtrip(fmt: str) -> None:
    serializer = MessageSerializer(fmt=fmt)  # type: ignore[arg-type]
    signal = TrendSignal(
        symbol="ETHUSDT",
        timeframe="15m",
        direction=TrendDirection.NEUTRAL,
        regime=MarketRegime.SIDEWAYS_RANGE,
        action=ActionRecommendation.HOLD,
        confidence=0.4,
        momentum_score=0.05,
        ema_fast=2000.0,
        ema_slow=1999.0,
        rsi_14=50.0,
        realized_volatility=0.25,
    )
    env = InsightEnvelope(payload=signal)
    raw = serializer.dumps(env)
    decoded = serializer.loads(raw)
    assert decoded["event_id"] == env.event_id
    assert decoded["payload"]["symbol"] == "ETHUSDT"


def test_event_bus_deduplication_and_dlq() -> None:
    async def _run() -> None:
        bus = InMemoryEventBus(serializer_format="json")
        received: list[str] = []

        async def ok_handler(msg: dict) -> None:
            received.append(msg["event_id"])

        async def failing_handler(msg: dict) -> None:
            raise RuntimeError("downstream boom")

        bus.subscribe("research.signals.v1", ok_handler)
        bus.subscribe("research.signals.v1", failing_handler)

        msg = {"event_id": "evt-123", "value": 42}
        await bus.publish("research.signals.v1", msg)
        await bus.publish("research.signals.v1", msg)

        assert received == ["evt-123"]
        assert bus.stats.published_count == 1
        assert bus.stats.deduplicated_count == 1
        assert bus.stats.delivered_count == 1
        assert bus.stats.dlq_count == 1
        assert len(bus.dlq) == 1

    asyncio.run(_run())
