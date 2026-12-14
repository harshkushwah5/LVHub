"""Shared execution wrapper recording health heartbeats and audit entries."""

from __future__ import annotations

import time
from collections.abc import Awaitable, Callable
from typing import TypeVar

from src.monitoring.audit_analyzer import LogAuditAnalyzer
from src.monitoring.health_monitor import HealthMonitor
from src.schemas.multi_agent import AuditLogEntry, ComponentRole

T = TypeVar("T")


class TrackedComponent:
    """Base helper for agents, coordinators, and managers with automatic telemetry."""

    def __init__(
        self,
        name: str,
        role: ComponentRole,
        health_monitor: HealthMonitor,
        audit_analyzer: LogAuditAnalyzer,
    ) -> None:
        self.name = name
        self.role = role
        self.health_monitor = health_monitor
        self.audit_analyzer = audit_analyzer

    async def execute_tracked(
        self,
        correlation_id: str,
        action: str,
        data_sources: list[str],
        fn: Callable[[], Awaitable[T]],
        summary_fn: Callable[[T], str],
    ) -> T:
        """Run async work while recording latency, heartbeat, and audit log entry."""
        start = time.perf_counter()
        try:
            result = await fn()
            elapsed_ms = (time.perf_counter() - start) * 1000.0
            self.health_monitor.record_heartbeat(self.name, self.role, elapsed_ms, ok=True)
            self.audit_analyzer.record(
                AuditLogEntry(
                    correlation_id=correlation_id,
                    actor=self.name,
                    action=action,
                    data_sources_used=tuple(data_sources),
                    decision_summary=summary_fn(result),
                    duration_ms=round(elapsed_ms, 2),
                    success=True,
                )
            )
            return result
        except Exception as exc:  # noqa: BLE001
            elapsed_ms = (time.perf_counter() - start) * 1000.0
            self.health_monitor.record_heartbeat(
                self.name, self.role, elapsed_ms, ok=False, details=str(exc)
            )
            self.audit_analyzer.record(
                AuditLogEntry(
                    correlation_id=correlation_id,
                    actor=self.name,
                    action=action,
                    data_sources_used=tuple(data_sources),
                    decision_summary=f"error: {exc}",
                    duration_ms=round(elapsed_ms, 2),
                    success=False,
                )
            )
            raise
