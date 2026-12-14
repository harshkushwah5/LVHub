"""Release Gate enforcing Data Quality + Human Approval before LVTrade delivery."""

from __future__ import annotations

from collections import OrderedDict

from src.messaging.event_bus import InMemoryEventBus
from src.monitoring.health_monitor import HealthMonitor
from src.schemas.contracts import InsightEnvelope, utc_now
from src.schemas.multi_agent import (
    ApprovalStatus,
    ComponentRole,
    ReleaseDecisionRequest,
    ReleaseGateRecord,
    SharedCoreQualityStatus,
    TestedRecommendation,
)


class ReleaseGate:
    """Two-stage gate: nothing reaches external LVTrade unless Data Quality AND Human Approval pass."""

    def __init__(
        self,
        event_bus: InMemoryEventBus,
        health_monitor: HealthMonitor,
        approved_topic: str = "research.approved.recommendations.v1",
    ) -> None:
        self.event_bus = event_bus
        self.health_monitor = health_monitor
        self.approved_topic = approved_topic
        self._records: OrderedDict[str, ReleaseGateRecord] = OrderedDict()

    def submit(
        self,
        recommendation: TestedRecommendation,
        quality_status: SharedCoreQualityStatus,
    ) -> ReleaseGateRecord:
        """Gate 1 check: block and drop to research-only if Data Quality fails; else await Human Approval."""
        if not quality_status.passed:
            record = ReleaseGateRecord(
                recommendation=recommendation,
                data_quality_passed=False,
                data_quality_reasons=list(quality_status.blocking_reasons),
                human_approval_status=ApprovalStatus.BLOCKED_DATA_QUALITY,
                research_only_fallback=True,
                executable_by_lvtrade=False,
            )
            self.health_monitor.record_heartbeat(
                "ReleaseGate",
                ComponentRole.GATE,
                latency_ms=1.0,
                ok=True,
                details="Gate 1 blocked: dropped to research-only",
            )
        else:
            record = ReleaseGateRecord(
                recommendation=recommendation,
                data_quality_passed=True,
                data_quality_reasons=[],
                human_approval_status=ApprovalStatus.PENDING_APPROVAL,
                research_only_fallback=False,
                executable_by_lvtrade=False,
            )
            self.health_monitor.record_heartbeat(
                "ReleaseGate",
                ComponentRole.GATE,
                latency_ms=1.0,
                ok=True,
                details="Gate 1 passed: awaiting human approval",
            )

        self._records[record.release_id] = record
        return record

    async def review(
        self,
        release_id: str,
        decision: ReleaseDecisionRequest,
    ) -> ReleaseGateRecord:
        """Gate 2 check: process human approval/rejection from the User Portal."""
        record = self._records.get(release_id)
        if record is None:
            raise KeyError(f"Release record not found: {release_id}")

        if not record.data_quality_passed:
            raise ValueError("Cannot approve recommendation blocked by Gate 1 (Data Quality failure).")

        if decision.decision == "approve":
            updated = record.model_copy(
                update={
                    "human_approval_status": ApprovalStatus.APPROVED,
                    "reviewed_by": decision.reviewer,
                    "reviewed_at": utc_now(),
                    "review_comment": decision.comment,
                    "executable_by_lvtrade": True,
                }
            )
            self._records[release_id] = updated
            await self.event_bus.publish(
                self.approved_topic,
                InsightEnvelope(payload=updated.recommendation),
            )
            return updated

        updated = record.model_copy(
            update={
                "human_approval_status": ApprovalStatus.REJECTED,
                "reviewed_by": decision.reviewer,
                "reviewed_at": utc_now(),
                "review_comment": decision.comment,
                "executable_by_lvtrade": False,
            }
        )
        self._records[release_id] = updated
        return updated

    def list_records(self, status_filter: ApprovalStatus | None = None) -> list[ReleaseGateRecord]:
        """List all release gate records (most recent first)."""
        items = list(reversed(self._records.values()))
        if status_filter is not None:
            return [r for r in items if r.human_approval_status == status_filter]
        return items

    def list_approved_for_lvtrade(self) -> list[ReleaseGateRecord]:
        """Return ONLY recommendations that passed both Data Quality and Human Approval."""
        return [
            r for r in reversed(self._records.values())
            if r.executable_by_lvtrade and r.data_quality_passed and r.human_approval_status == ApprovalStatus.APPROVED
        ]
