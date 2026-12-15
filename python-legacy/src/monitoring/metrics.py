"""Thread-safe SQLite metrics collector for LVHub monitoring."""

from __future__ import annotations

import json
import sqlite3
import threading
from datetime import UTC, datetime, timedelta
from pathlib import Path
from typing import Any

TRACKED_METRICS = (
    "pipeline_runs_total",
    "pipeline_duration_seconds",
    "api_calls_total",
    "api_errors_total",
    "api_latency_seconds",
    "data_freshness_seconds",
    "agent_runs_total",
    "gate_decisions_total",
    "telegram_messages_sent",
)


class MetricsCollector:
    """Thread-safe SQLite metrics store persisting counters and gauges to data/metrics/metrics.db."""

    def __init__(self, db_path: str | Path = Path("data/metrics/metrics.db")) -> None:
        self.db_path = Path(db_path)
        self._lock = threading.Lock()
        self._init_db()

    def _connect(self) -> sqlite3.Connection:
        self.db_path.parent.mkdir(parents=True, exist_ok=True)
        conn = sqlite3.connect(str(self.db_path), timeout=10.0)
        conn.row_factory = sqlite3.Row
        return conn

    def _init_db(self) -> None:
        with self._lock, self._connect() as conn:
            conn.execute(
                """
                CREATE TABLE IF NOT EXISTS metrics (
                    id INTEGER PRIMARY KEY AUTOINCREMENT,
                    metric TEXT NOT NULL,
                    value REAL NOT NULL,
                    labels_json TEXT NOT NULL,
                    recorded_at TEXT NOT NULL
                )
                """
            )
            conn.execute("CREATE INDEX IF NOT EXISTS idx_metrics_name_time ON metrics (metric, recorded_at)")

    def record(
        self,
        metric: str,
        value: float = 1.0,
        labels: dict[str, Any] | None = None,
        recorded_at: datetime | None = None,
    ) -> int:
        """Record a metric observation thread-safely."""
        ts = (recorded_at or datetime.now(UTC)).isoformat()
        labels_json = json.dumps(labels or {}, sort_keys=True)
        with self._lock, self._connect() as conn:
            cur = conn.execute(
                "INSERT INTO metrics (metric, value, labels_json, recorded_at) VALUES (?, ?, ?, ?)",
                (metric, float(value), labels_json, ts),
            )
            return int(cur.lastrowid or 0)

    def get_recent(
        self,
        metric: str,
        hours: int | None = None,
        limit: int = 100,
    ) -> list[dict[str, Any]]:
        """Return recent observations for a given metric."""
        with self._lock, self._connect() as conn:
            if hours is not None:
                cutoff = (datetime.now(UTC) - timedelta(hours=hours)).isoformat()
                rows = conn.execute(
                    "SELECT id, metric, value, labels_json, recorded_at FROM metrics "
                    "WHERE metric = ? AND recorded_at >= ? ORDER BY id DESC LIMIT ?",
                    (metric, cutoff, limit),
                ).fetchall()
            else:
                rows = conn.execute(
                    "SELECT id, metric, value, labels_json, recorded_at FROM metrics "
                    "WHERE metric = ? ORDER BY id DESC LIMIT ?",
                    (metric, limit),
                ).fetchall()
        return [
            {
                "id": r["id"],
                "metric": r["metric"],
                "value": float(r["value"]),
                "labels": json.loads(r["labels_json"]),
                "recorded_at": r["recorded_at"],
            }
            for r in rows
        ]

    def get_total(
        self,
        metric: str,
        label_filter: dict[str, Any] | None = None,
        hours: int | None = None,
    ) -> float:
        """Sum metric values matching optional label filters and lookback hours."""
        rows = self.get_recent(metric, hours=hours, limit=10_000)
        total = 0.0
        for r in rows:
            if label_filter and any(r["labels"].get(k) != v for k, v in label_filter.items()):
                continue
            total += float(r["value"])
        return round(total, 6)

    def get_api_counts_24h(self) -> dict[str, int]:
        """Return 24-hour API call counts grouped by service."""
        services = ("angel", "tavily", "openai")
        return {
            svc: int(self.get_total("api_calls_total", label_filter={"service": svc}, hours=24))
            for svc in services
        }

    def get_error_rate_7d(self) -> list[dict[str, Any]]:
        """Return daily API error rate (%) over the last 7 days."""
        calls = self.get_recent("api_calls_total", hours=24 * 7, limit=10_000)
        errors = self.get_recent("api_errors_total", hours=24 * 7, limit=10_000)
        today = datetime.now(UTC).date()
        result: list[dict[str, Any]] = []
        for offset in range(6, -1, -1):
            d_str = (today - timedelta(days=offset)).isoformat()
            day_calls = sum(r["value"] for r in calls if r["recorded_at"][:10] == d_str)
            day_errs = sum(r["value"] for r in errors if r["recorded_at"][:10] == d_str)
            rate = round((day_errs / day_calls) * 100.0, 2) if day_calls > 0 else 0.0
            result.append(
                {"date": d_str, "calls": int(day_calls), "errors": int(day_errs), "error_rate_pct": rate}
            )
        return result


_DEFAULT_COLLECTOR: MetricsCollector | None = None


def get_metrics_collector(db_path: str | Path = Path("data/metrics/metrics.db")) -> MetricsCollector:
    """Return a shared MetricsCollector instance."""
    global _DEFAULT_COLLECTOR
    if _DEFAULT_COLLECTOR is None or _DEFAULT_COLLECTOR.db_path != Path(db_path):
        _DEFAULT_COLLECTOR = MetricsCollector(db_path=db_path)
    return _DEFAULT_COLLECTOR
