"""Tests for exponential backoff retry decorator (sync & async, backoff timing, exhaustion)."""

from __future__ import annotations

import asyncio

import pytest

from src.core.retry import retry


def test_retry_async_succeeds_and_tracks_backoff_timing() -> None:
    sleeps: list[float] = []
    attempts = 0

    async def _sleep(sec: float) -> None:
        sleeps.append(sec)

    @retry(max_attempts=3, backoff=2.0, exceptions=(RuntimeError,), jitter=0.0, sleep_fn=_sleep)
    async def _flaky() -> str:
        nonlocal attempts
        attempts += 1
        if attempts < 3:
            raise RuntimeError("transient error")
        return "ok"

    assert asyncio.run(_flaky()) == "ok"
    assert attempts == 3
    assert sleeps == [1.0, 2.0]


def test_retry_sync_exhausted_raises_with_context() -> None:
    sleeps: list[float] = []

    @retry(max_attempts=3, backoff=2.0, exceptions=(ValueError,), jitter=0.0, sleep_fn=sleeps.append)
    def _always_fails() -> None:
        raise ValueError("bad response")

    with pytest.raises(ValueError) as exc_info:
        _always_fails()
    assert len(sleeps) == 2
    assert any("Retry exhausted after 3 attempts" in n for n in getattr(exc_info.value, "__notes__", []))
