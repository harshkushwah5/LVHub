"""Continuous health checks across Manager, Agents, Release Gate, and Shared Core."""

from __future__ import annotations

from datetime import datetime, timezone

from src.schemas.contracts import NewsItem, OHLCVBar, utc_now
from src.schemas.multi_agent import (
    AgentHealthStatus,
    ComponentHealth,
    ComponentRole,
    DataFreshnessReport,
    HealthAlert,
    HealthMonitorSnapshot,
)


class HealthMonitor:
    """Tracks heartbeats of Manager, 6 Agents, Release Gate, and Shared Core data freshness."""

    def __init__(self, max_data_age_seconds: int = 300) -> None:
        self.max_data_age_seconds = max_data_age_seconds
        self._components: dict[str, ComponentHealth] = {}
        self._freshness: dict[str, DataFreshnessReport] = {}
        self._register_defaults()

    def _register_defaults(self) -> None:
        defaults: list[tuple[str, ComponentRole]] = [
            ("ResearchManager", ComponentRole.MANAGER),
            ("MarketTrendAgent", ComponentRole.AGENT),
            ("NewsSentimentAgent", ComponentRole.AGENT),
            ("HistoricalDataAgent", ComponentRole.AGENT),
            ("StrategyTestingAgent", ComponentRole.AGENT),
            ("RiskAgent", ComponentRole.AGENT),
            ("TradeAnalysisAgent", ComponentRole.AGENT),
            ("ReleaseGate", ComponentRole.GATE),
            ("SharedResearchCore", ComponentRole.CORE),
        ]
        for name, role in defaults:
            self._components[name] = ComponentHealth(name=name, role=role)

    def record_heartbeat(
        self,
        name: str,
        role: ComponentRole,
        latency_ms: float,
        ok: bool = True,
        details: str = "ok",
    ) -> ComponentHealth:
        """Update runtime health metrics for a platform component."""
        existing = self._components.get(name)
        error_count = existing.error_count if existing else 0
        if not ok:
            error_count += 1
            status = AgentHealthStatus.UNHEALTHY if error_count >= 3 else AgentHealthStatus.DEGRADED
        elif latency_ms > 2000.0:
            status = AgentHealthStatus.DEGRADED
        else:
            status = AgentHealthStatus.HEALTHY

        health = ComponentHealth(
            name=name,
            role=role,
            status=status,
            last_heartbeat=utc_now(),
            latency_ms=round(latency_ms, 2),
            error_count=error_count,
            details=details,
        )
        self._components[name] = health
        return health

    def evaluate_data_freshness(
        self,
        bars: list[OHLCVBar] | None = None,
        news_items: list[NewsItem] | None = None,
        reference_time: datetime | None = None,
    ) -> list[DataFreshnessReport]:
        """Validate < 5 min freshness and absence of missing data on core inputs."""
        now = reference_time or datetime.now(timezone.utc)
        reports: list[DataFreshnessReport] = []

        if bars is not None:
            if not bars:
                report = DataFreshnessReport(
                    source="market_ohlcv",
                    last_updated=None,
                    age_seconds=None,
                    is_fresh=False,
                    missing_fields=["bars"],
                    missing_data_detected=True,
                )
            else:
                latest_ts = max(
                    b.timestamp if b.timestamp.tzinfo else b.timestamp.replace(tzinfo=timezone.utc)
                    for b in bars
                )
                age = max(0.0, (now - latest_ts).total_seconds())
                report = DataFreshnessReport(
                    source="market_ohlcv",
                    last_updated=latest_ts,
                    age_seconds=round(age, 2),
                    is_fresh=age <= self.max_data_age_seconds,
                    missing_fields=[],
                    missing_data_detected=False,
                )
            self._freshness["market_ohlcv"] = report
            reports.append(report)

        if news_items is not None:
            if not news_items:
                n_report = DataFreshnessReport(
                    source="news_sentiment_stream",
                    last_updated=None,
                    age_seconds=None,
                    is_fresh=True,
                    missing_fields=[],
                    missing_data_detected=False,
                )
            else:
                latest_news = max(
                    n.published_at if n.published_at.tzinfo else n.published_at.replace(tzinfo=timezone.utc)
                    for n in news_items
                )
                age = max(0.0, (now - latest_news).total_seconds())
                n_report = DataFreshnessReport(
                    source="news_sentiment_stream",
                    last_updated=latest_news,
                    age_seconds=round(age, 2),
                    is_fresh=age <= max(self.max_data_age_seconds * 12, 3600),
                    missing_fields=[],
                    missing_data_detected=False,
                )
            self._freshness["news_sentiment_stream"] = n_report
            reports.append(n_report)

        return reports

    def snapshot(self) -> HealthMonitorSnapshot:
        """Return full health snapshot and alerts for the User Portal."""
        components = list(self._components.values())
        freshness = list(self._freshness.values())
        alerts: list[HealthAlert] = []

        overall = AgentHealthStatus.HEALTHY
        for comp in components:
            if comp.status == AgentHealthStatus.UNHEALTHY:
                overall = AgentHealthStatus.UNHEALTHY
                alerts.append(
                    HealthAlert(
                        component=comp.name,
                        severity="critical",
                        message=f"{comp.name} unhealthy ({comp.details})",
                    )
                )
            elif comp.status == AgentHealthStatus.DEGRADED:
                if overall == AgentHealthStatus.HEALTHY:
                    overall = AgentHealthStatus.DEGRADED
                alerts.append(
                    HealthAlert(
                        component=comp.name,
                        severity="warning",
                        message=f"{comp.name} degraded ({comp.details})",
                    )
                )

        for df_rep in freshness:
            if df_rep.missing_data_detected:
                if overall == AgentHealthStatus.HEALTHY:
                    overall = AgentHealthStatus.DEGRADED
                alerts.append(
                    HealthAlert(
                        component=df_rep.source,
                        severity="critical",
                        message=f"Missing data detected in {df_rep.source}: {df_rep.missing_fields}",
                    )
                )
            elif not df_rep.is_fresh:
                if overall == AgentHealthStatus.HEALTHY:
                    overall = AgentHealthStatus.DEGRADED
                alerts.append(
                    HealthAlert(
                        component=df_rep.source,
                        severity="warning",
                        message=f"Data source {df_rep.source} is stale (age={df_rep.age_seconds}s > {self.max_data_age_seconds}s).",
                    )
                )

        return HealthMonitorSnapshot(
            overall_status=overall,
            components=components,
            data_freshness=freshness,
            alerts=alerts,
        )
