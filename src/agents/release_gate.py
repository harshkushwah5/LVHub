"""Release Gate enforcing Data Quality, Statistical Significance, and Human Approval before LVTrade delivery."""

from __future__ import annotations

from collections import OrderedDict
from collections.abc import Callable

from scipy import stats as scipy_stats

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
        min_sample_size: int = 20,
        max_p_value: float = 0.05,
    ) -> None:
        self.event_bus = event_bus
        self.health_monitor = health_monitor
        self.approved_topic = approved_topic
        self.min_sample_size = min_sample_size
        self.max_p_value = max_p_value
        self._records: OrderedDict[str, ReleaseGateRecord] = OrderedDict()

    def evaluate_statistical_quality(
        self,
        sample_size: int | None = None,
        win_rate: float | None = None,
        returns: list[float] | None = None,
    ) -> tuple[bool, list[str]]:
        """Check minimum sample size and statistical significance (binomial or t-test)."""
        reasons: list[str] = []

        if sample_size is not None and sample_size < self.min_sample_size:
            reasons.append(
                f"Sample size {sample_size} is below minimum required {self.min_sample_size}."
            )

        if returns is not None and len(returns) >= 2:
            _, p_val = scipy_stats.ttest_1samp(returns, popmean=0.0, alternative="greater")
            p_value = float(p_val)
            if p_value > self.max_p_value:
                reasons.append(
                    f"Return mean is not statistically significant (p={p_value:.4f} > {self.max_p_value})."
                )
        elif sample_size is not None and sample_size > 0 and win_rate is not None:
            wins = max(0, min(sample_size, round(win_rate * sample_size)))
            test_res = scipy_stats.binomtest(wins, n=sample_size, p=0.5, alternative="greater")
            if float(test_res.pvalue) > self.max_p_value:
                reasons.append(
                    f"Win rate {win_rate:.1%} is not statistically significant (p={test_res.pvalue:.4f} > {self.max_p_value})."
                )

        return len(reasons) == 0, reasons

    def submit(
        self,
        recommendation: TestedRecommendation,
        quality_status: SharedCoreQualityStatus,
        sample_size: int | None = None,
        win_rate: float | None = None,
        returns: list[float] | None = None,
    ) -> ReleaseGateRecord:
        """Gate 1 check: block and drop to research-only if Data Quality or significance fails; else await Human Approval."""
        stats_ok, stats_reasons = self.evaluate_statistical_quality(
            sample_size=sample_size,
            win_rate=win_rate,
            returns=returns,
        )
        gate1_passed = quality_status.passed and stats_ok
        all_reasons = [*quality_status.blocking_reasons, *stats_reasons]

        if not gate1_passed:
            record = ReleaseGateRecord(
                recommendation=recommendation,
                data_quality_passed=False,
                data_quality_reasons=all_reasons,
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
        """Gate 2 check: process human approval/rejection from the User Portal or CLI."""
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

    async def prompt_cli_approval(
        self,
        release_id: str,
        reviewer: str = "cli_operator",
        input_fn: Callable[[str], str] = input,
    ) -> ReleaseGateRecord:
        """Interactive CLI placeholder for Gate 2 human approval."""
        record = self._records.get(release_id)
        if record is None:
            raise KeyError(f"Release record not found: {release_id}")
        if not record.data_quality_passed:
            raise ValueError("Cannot approve recommendation blocked by Gate 1 (Data Quality failure).")

        rec = record.recommendation
        prompt = (
            f"\n[ReleaseGate CLI Approval]\n"
            f"  Release ID : {release_id}\n"
            f"  Symbol     : {rec.symbol}\n"
            f"  Action     : {rec.action.value}\n"
            f"  Strategy   : {rec.strategy_name}\n"
            f"  Confidence : {rec.confidence:.2f}\n"
            f"  Size Frac  : {rec.recommended_position_fraction:.2%}\n"
            f"Approve for LVTrade? [approve/reject]: "
        )
        raw = input_fn(prompt).strip().lower()
        decision = "approve" if raw in ("a", "y", "yes", "approve") else "reject"
        return await self.review(
            release_id=release_id,
            decision=ReleaseDecisionRequest(
                decision=decision,
                reviewer=reviewer,
                comment=f"CLI decision: {raw or decision}",
            ),
        )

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
