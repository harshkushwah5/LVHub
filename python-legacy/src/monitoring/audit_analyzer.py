"""Independent, append-only Log & Audit Analyzer reporting exclusively to User Portal."""

from __future__ import annotations

from collections import Counter

from src.schemas.multi_agent import AuditInsight, AuditLogEntry


class LogAuditAnalyzer:
    """Immutable append-only audit store; reports insights to User Portal (not Research Manager)."""

    def __init__(self, slow_threshold_ms: float = 1000.0) -> None:
        self._entries: list[AuditLogEntry] = []
        self.slow_threshold_ms = slow_threshold_ms

    def record(self, entry: AuditLogEntry) -> None:
        """Append an immutable audit log entry; existing entries cannot be edited or deleted."""
        frozen_copy = entry.model_copy(deep=True)
        self._entries.append(frozen_copy)

    def recent_entries(self, limit: int = 50) -> tuple[AuditLogEntry, ...]:
        """Return an immutable tuple of the most recent audit entries."""
        if limit <= 0:
            return ()
        return tuple(self._entries[-limit:])

    def analyze(self) -> AuditInsight:
        """Synthesize activity, reliability, and data usage metrics for the User Portal."""
        entries = tuple(self._entries)
        if not entries:
            return AuditInsight(
                total_events=0,
                success_rate=1.0,
                avg_duration_ms=0.0,
                recommendations=["No agent activity recorded yet."],
            )

        total = len(entries)
        successes = sum(1 for e in entries if e.success)
        avg_dur = sum(e.duration_ms for e in entries) / total
        actor_counts = Counter(e.actor for e in entries)

        data_counts: Counter[str] = Counter()
        for entry in entries:
            data_counts.update(entry.data_sources_used)

        anomalies: list[str] = []
        failed_actors = sorted({e.actor for e in entries if not e.success})
        if failed_actors:
            anomalies.append(f"Execution failures observed in: {', '.join(failed_actors)}.")

        slow_actors = sorted({e.actor for e in entries if e.duration_ms > self.slow_threshold_ms})
        if slow_actors:
            anomalies.append(
                f"High latency (>{self.slow_threshold_ms:.0f}ms) observed in: {', '.join(slow_actors)}."
            )

        recommendations: list[str] = []
        if anomalies:
            recommendations.append("Review flagged actors in User Portal and inspect latency/error traces.")
        else:
            recommendations.append(
                "All audited actors operating within nominal latency and reliability bounds."
            )

        return AuditInsight(
            total_events=total,
            success_rate=round(successes / total, 4),
            avg_duration_ms=round(avg_dur, 2),
            top_actors=dict(actor_counts.most_common(10)),
            data_usage_counts=dict(data_counts),
            anomalies=anomalies,
            recommendations=recommendations,
        )
