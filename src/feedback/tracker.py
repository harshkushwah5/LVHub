"""Performance tracker computing hit rate, slippage, latency, rolling 30d accuracy, and strategy confidence."""

from __future__ import annotations

from collections import defaultdict
from datetime import datetime, timedelta, timezone
from typing import Any

from src.core.shared_core import SharedResearchCore


def _parse_iso(raw: str | None) -> datetime | None:
    if not raw:
        return None
    try:
        dt = datetime.fromisoformat(str(raw).replace("Z", "+00:00"))
        return dt if dt.tzinfo else dt.replace(tzinfo=timezone.utc)
    except ValueError:
        return None


class PerformanceTracker:
    """Computes recommendation accuracy, slippage, latency, and strategy self-improvement signals."""

    def __init__(
        self,
        shared_core: SharedResearchCore,
        high_slippage_bps: float = 25.0,
    ) -> None:
        self.shared_core = shared_core
        self.high_slippage_bps = high_slippage_bps

    def compute_metrics(
        self,
        feedback_rows: list[dict[str, Any]],
        total_recommendations: int | None = None,
        now: datetime | None = None,
    ) -> dict[str, Any]:
        """Compute hit rate, avg slippage, latency, rolling 30-day accuracy, and P&L attribution."""
        ref_now = now or datetime.now(timezone.utc)
        cutoff_30d = ref_now - timedelta(days=30)

        executed = [r for r in feedback_rows if r.get("status", "executed") == "executed"]
        made = total_recommendations if total_recommendations is not None else len(feedback_rows)

        if not executed:
            return {
                "recommendations_made": made,
                "recommendations_executed": 0,
                "hit_rate": 0.0,
                "avg_slippage": 0.0,
                "avg_slippage_bps": 0.0,
                "avg_latency_seconds": 0.0,
                "rolling_30d_hit_rate": 0.0,
                "rolling_30d_count": 0,
                "lvhub_attributed_pnl": 0.0,
                "high_slippage_symbols": [],
            }

        wins = sum(1 for r in executed if float(r.get("actual_pnl", 0.0)) > 0)
        avg_slip = sum(float(r.get("slippage", 0.0)) for r in executed) / len(executed)
        avg_slip_bps = sum(float(r.get("slippage_bps", 0.0)) for r in executed) / len(executed)
        avg_latency = sum(float(r.get("latency_seconds", 0.0)) for r in executed) / len(executed)
        total_pnl = sum(float(r.get("actual_pnl", 0.0)) for r in executed)

        rolling_rows = [
            r
            for r in executed
            if (_parse_iso(r.get("executed_at")) or ref_now) >= cutoff_30d
        ]
        rolling_wins = sum(1 for r in rolling_rows if float(r.get("actual_pnl", 0.0)) > 0)
        rolling_hit = rolling_wins / len(rolling_rows) if rolling_rows else 0.0

        sym_slip: dict[str, list[float]] = defaultdict(list)
        for r in executed:
            sym_slip[str(r.get("symbol", "")).upper()].append(abs(float(r.get("slippage_bps", 0.0))))
        high_slip_syms = sorted(
            sym
            for sym, vals in sym_slip.items()
            if vals and (sum(vals) / len(vals)) > self.high_slippage_bps
        )

        return {
            "recommendations_made": made,
            "recommendations_executed": len(executed),
            "hit_rate": round(wins / len(executed), 4),
            "avg_slippage": round(avg_slip, 4),
            "avg_slippage_bps": round(avg_slip_bps, 2),
            "avg_latency_seconds": round(avg_latency, 2),
            "rolling_30d_hit_rate": round(rolling_hit, 4),
            "rolling_30d_count": len(rolling_rows),
            "lvhub_attributed_pnl": round(total_pnl, 4),
            "high_slippage_symbols": high_slip_syms,
        }

    @staticmethod
    def compute_strategy_confidence(
        feedback_rows: list[dict[str, Any]],
        base_confidence: float = 0.70,
    ) -> dict[str, dict[str, Any]]:
        """Adjust strategy confidence scores based on realized hit rate and slippage."""
        grouped: dict[str, list[dict[str, Any]]] = defaultdict(list)
        for row in feedback_rows:
            grouped[str(row.get("strategy_name") or "default")].append(row)

        confidences: dict[str, dict[str, Any]] = {}
        for strat, rows in sorted(grouped.items()):
            wins = sum(1 for r in rows if float(r.get("actual_pnl", 0.0)) > 0)
            hit_rate = wins / len(rows)
            avg_slip = sum(float(r.get("slippage", 0.0)) for r in rows) / len(rows)

            if hit_rate < 0.45:
                conf = max(0.20, round(base_confidence - 0.25, 4))
                note = f"Lowered confidence due to low hit rate ({hit_rate:.1%})."
            elif hit_rate >= 0.60:
                conf = min(0.95, round(base_confidence + 0.15, 4))
                note = f"Boosted confidence due to strong hit rate ({hit_rate:.1%})."
            else:
                conf = round(base_confidence, 4)
                note = f"Neutral confidence at {hit_rate:.1%} hit rate."

            confidences[strat] = {
                "strategy_name": strat,
                "confidence": conf,
                "hit_rate": round(hit_rate, 4),
                "avg_slippage": round(avg_slip, 4),
                "sample_size": len(rows),
                "notes": note,
            }
        return confidences

    async def update_strategy_confidences(
        self,
        feedback_rows: list[dict[str, Any]],
        base_confidence: float = 0.70,
    ) -> dict[str, dict[str, Any]]:
        """Compute and persist per-strategy confidence scores in LVHub's database."""
        confidences = self.compute_strategy_confidence(feedback_rows, base_confidence=base_confidence)
        if self.shared_core.has_persistence:
            for strat, info in confidences.items():
                await self.shared_core.save_strategy_confidence(
                    strategy_name=strat,
                    confidence=info["confidence"],
                    hit_rate=info["hit_rate"],
                    avg_slippage=info["avg_slippage"],
                    sample_size=info["sample_size"],
                    notes=info["notes"],
                )
        return confidences
