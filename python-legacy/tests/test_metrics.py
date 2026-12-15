"""Tests for thread-safe SQLite MetricsCollector."""

from __future__ import annotations

import threading
from pathlib import Path

from src.monitoring.metrics import MetricsCollector


def test_metrics_recording_and_queries(tmp_path: Path) -> None:
    db_path = tmp_path / "metrics" / "metrics.db"
    collector = MetricsCollector(db_path=db_path)
    assert db_path.is_file()

    collector.record("api_calls_total", 1, {"service": "angel"})
    collector.record("api_calls_total", 1, {"service": "angel"})
    collector.record("api_calls_total", 1, {"service": "tavily"})
    collector.record("api_errors_total", 1, {"service": "angel"})
    collector.record("pipeline_runs_total", 1, {"status": "success"})

    assert collector.get_total("api_calls_total", {"service": "angel"}) == 2.0
    counts = collector.get_api_counts_24h()
    assert counts["angel"] == 2
    assert counts["tavily"] == 1
    assert counts["openai"] == 0

    err_7d = collector.get_error_rate_7d()
    assert len(err_7d) == 7
    assert err_7d[-1]["errors"] == 1


def test_metrics_thread_safety(tmp_path: Path) -> None:
    collector = MetricsCollector(db_path=tmp_path / "metrics.db")

    def _worker() -> None:
        for _ in range(20):
            collector.record("agent_runs_total", 1, {"agent": "trend", "status": "success"})

    threads = [threading.Thread(target=_worker) for _ in range(4)]
    for t in threads:
        t.start()
    for t in threads:
        t.join()

    assert collector.get_total("agent_runs_total", {"agent": "trend"}) == 80.0
