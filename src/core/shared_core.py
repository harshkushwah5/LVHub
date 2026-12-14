"""Shared Research Core managing live quality status and LVTrade execution feedback."""

from __future__ import annotations

from collections import deque
from datetime import datetime

from src.monitoring.health_monitor import HealthMonitor
from src.schemas.contracts import NewsItem, OHLCVBar
from src.schemas.multi_agent import (
    AgentHealthStatus,
    ExecutionFeedbackRecord,
    ExecutionFeedbackSummary,
    SharedCoreQualityStatus,
)


class SharedResearchCore:
    """Central data, quality status, and execution-feedback store for all agents."""

    def __init__(
        self,
        health_monitor: HealthMonitor,
        max_feedback_records: int = 500,
    ) -> None:
        self.health_monitor = health_monitor
        self._feedback: deque[ExecutionFeedbackRecord] = deque(maxlen=max_feedback_records)
        self._latest_quality: SharedCoreQualityStatus | None = None

    def record_execution_feedback(self, record: ExecutionFeedbackRecord) -> ExecutionFeedbackSummary:
        """Store execution feedback (fills, slippage, realized P&L, rejects) from LVTrade."""
        self._feedback.append(record)
        return self.feedback_summary(symbol=record.symbol)

    def feedback_summary(self, symbol: str | None = None, recent_limit: int = 10) -> ExecutionFeedbackSummary:
        """Aggregate stored execution feedback for agents (e.g. TradeAnalysis, Risk, StrategyTesting)."""
        records = [
            r for r in self._feedback
            if symbol is None or r.symbol.upper() == symbol.upper()
        ]
        if not records:
            return ExecutionFeedbackSummary(
                total_feedbacks=0,
                fill_rate=1.0,
                avg_slippage_bps=0.0,
                total_realized_pnl=0.0,
                reject_count=0,
                recent_records=[],
            )

        total = len(records)
        filled_or_partial = sum(1 for r in records if r.order_status in ("filled", "partial"))
        rejects = sum(1 for r in records if r.order_status == "rejected")
        avg_slip = sum(r.slippage_bps for r in records) / total
        total_pnl = sum(r.realized_pnl for r in records)

        return ExecutionFeedbackSummary(
            total_feedbacks=total,
            fill_rate=round(filled_or_partial / total, 4),
            avg_slippage_bps=round(avg_slip, 2),
            total_realized_pnl=round(total_pnl, 4),
            reject_count=rejects,
            recent_records=records[-recent_limit:],
        )

    def publish_quality_status(
        self,
        bars: list[OHLCVBar] | None = None,
        news_items: list[NewsItem] | None = None,
        reference_time: datetime | None = None,
    ) -> SharedCoreQualityStatus:
        """Evaluate freshness (<5 min), completeness, and source health for the Release Gate."""
        freshness_reports = self.health_monitor.evaluate_data_freshness(
            bars=bars,
            news_items=news_items,
            reference_time=reference_time,
        )
        health_snap = self.health_monitor.snapshot()

        freshness_ok = all(r.is_fresh for r in freshness_reports) if freshness_reports else False
        completeness_ok = all(not r.missing_data_detected for r in freshness_reports) if freshness_reports else False
        source_health_ok = health_snap.overall_status != AgentHealthStatus.UNHEALTHY

        blocking_reasons: list[str] = []
        if not freshness_ok:
            stale_sources = [r.source for r in freshness_reports if not r.is_fresh]
            blocking_reasons.append(f"Stale data (>5 min) in sources: {', '.join(stale_sources) or 'none'}")
        if not completeness_ok:
            incomplete = [r.source for r in freshness_reports if r.missing_data_detected]
            blocking_reasons.append(f"Incomplete/missing data in sources: {', '.join(incomplete) or 'none'}")
        if not source_health_ok:
            blocking_reasons.append("One or more platform components reported unhealthy status.")

        status = SharedCoreQualityStatus(
            freshness_ok=freshness_ok,
            completeness_ok=completeness_ok,
            source_health_ok=source_health_ok,
            feedback_connected=len(self._feedback) > 0,
            passed=freshness_ok and completeness_ok and source_health_ok,
            blocking_reasons=blocking_reasons,
            data_freshness=freshness_reports,
        )
        self._latest_quality = status
        return status

    def latest_quality_status(self) -> SharedCoreQualityStatus | None:
        """Return most recently published live quality status."""
        return self._latest_quality
