"""Tests for CircuitBreaker state transitions, concurrency safety, and /api/health/circuits."""

from __future__ import annotations

import threading

import pytest
from fastapi.testclient import TestClient

from src.api.app import create_app
from src.config import Settings
from src.core.circuit_breaker import CircuitBreaker, CircuitOpenError, CircuitState
from src.messaging.event_bus import InMemoryEventBus


def test_circuit_breaker_closed_open_half_open_closed() -> None:
    now = 100.0
    cb = CircuitBreaker("test_svc", failure_threshold=5, recovery_timeout_seconds=300.0, clock_fn=lambda: now)

    assert cb.state == CircuitState.CLOSED
    for i in range(4):
        cb.record_failure(f"err-{i}")
        assert cb.state == CircuitState.CLOSED

    # 5th consecutive failure -> OPEN
    cb.record_failure("err-5")
    assert cb.state == CircuitState.OPEN
    with pytest.raises(CircuitOpenError):
        cb.before_call()

    # After 5 minutes (300s) -> HALF_OPEN
    now += 300.0
    assert cb.state == CircuitState.HALF_OPEN

    # Probe succeeds -> CLOSED
    res = cb.call(lambda: "ok")
    assert res == "ok"
    assert cb.state == CircuitState.CLOSED


def test_circuit_breaker_concurrent_safety_and_api() -> None:
    cb = CircuitBreaker("concurrent", failure_threshold=50, recovery_timeout_seconds=60.0)
    errors: list[Exception] = []

    def _worker() -> None:
        try:
            for _ in range(25):
                cb.call(lambda: 1)
        except Exception as exc:
            errors.append(exc)

    threads = [threading.Thread(target=_worker) for _ in range(4)]
    for t in threads:
        t.start()
    for t in threads:
        t.join()

    assert errors == []
    assert cb.status()["state"] == "CLOSED"

    app = create_app(settings=Settings(app_env="development"), event_bus=InMemoryEventBus())
    client = TestClient(app)
    resp = client.get("/api/health/circuits")
    assert resp.status_code == 200
    assert "angel" in resp.json()["circuits"]
    assert "tavily" in resp.json()["circuits"]
    assert "openai" in resp.json()["circuits"]
