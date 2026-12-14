"""Shared execution wrapper, abstract BaseAgent, and telemetry helpers."""

from __future__ import annotations

import time
from abc import ABC, abstractmethod
from collections.abc import Awaitable, Callable
from typing import Any, TypeVar

from src.monitoring.audit_analyzer import LogAuditAnalyzer
from src.monitoring.health_monitor import HealthMonitor
from src.schemas.multi_agent import (
    AgentHealthStatus,
    AuditLogEntry,
    ComponentHealth,
    ComponentRole,
    ResearchTaskRequest,
)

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


class BaseAgent(TrackedComponent, ABC):
    """Abstract base class for all LVHub research agents."""

    def __init__(
        self,
        name: str,
        health_monitor: HealthMonitor,
        audit_analyzer: LogAuditAnalyzer,
        role: ComponentRole = ComponentRole.AGENT,
    ) -> None:
        super().__init__(name=name, role=role, health_monitor=health_monitor, audit_analyzer=audit_analyzer)

    @abstractmethod
    async def run(self, task: ResearchTaskRequest, correlation_id: str) -> Any:
        """Execute the agent's primary research task and return a structured result."""

    def health_check(self) -> ComponentHealth:
        """Return the latest recorded health status for this agent."""
        snapshot = self.health_monitor.snapshot()
        for component in snapshot.components:
            if component.name == self.name:
                return component
        return ComponentHealth(
            name=self.name,
            role=self.role,
            status=AgentHealthStatus.HEALTHY,
            details="initialized (no executions yet)",
        )

    def get_status(self) -> dict[str, Any]:
        """Return a JSON-serializable runtime status summary for this agent."""
        health = self.health_check()
        return {
            "name": health.name,
            "role": health.role.value,
            "status": health.status.value,
            "latency_ms": health.latency_ms,
            "error_count": health.error_count,
            "last_heartbeat": health.last_heartbeat.isoformat(),
            "details": health.details,
        }
