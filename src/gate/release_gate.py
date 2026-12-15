"""Release Gate module (Blueprint v2 ReleaseGate + Day 12 ReleaseGateV2 for DailyBrief)."""

from __future__ import annotations

import json
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

from src.agents.release_gate import ReleaseGate
from src.core.logging import get_logger
from src.data_ingestion.storage import is_data_fresh
from src.schemas.daily_brief import DailyBrief

logger = get_logger("lvhub.release_gate_v2")


class ReleaseGateV2:
    """Two-stage gate validating DailyBrief outputs before human approval."""

    def __init__(
        self,
        raw_market_dir: str | Path = Path("data/raw/market"),
        gate_state_dir: str | Path = Path("data/processed/gate"),
        max_data_age_hours: float = 4.0,
        min_confidence: int = 30,
    ) -> None:
        self.raw_market_dir = Path(raw_market_dir)
        self.gate_state_dir = Path(gate_state_dir)
        self.max_data_age_hours = max_data_age_hours
        self.min_confidence = min_confidence
        self._records: dict[str, dict[str, Any]] = {}

    def _persist_record(self, brief_id: str, record: dict[str, Any]) -> None:
        self._records[brief_id] = record
        self.gate_state_dir.mkdir(parents=True, exist_ok=True)
        (self.gate_state_dir / f"{brief_id}.json").write_text(
            json.dumps(record, indent=2), encoding="utf-8"
        )
        (self.gate_state_dir / "latest.json").write_text(
            json.dumps(record, indent=2), encoding="utf-8"
        )

    def _load_record(self, brief_id: str) -> dict[str, Any]:
        if brief_id in self._records:
            return self._records[brief_id]
        path = self.gate_state_dir / f"{brief_id}.json"
        if not path.is_file():
            raise KeyError(f"ReleaseGateV2 brief record not found: {brief_id}")
        loaded = json.loads(path.read_text(encoding="utf-8"))
        self._records[brief_id] = loaded
        return loaded

    def latest_status(self) -> dict[str, Any] | None:
        """Return the most recent Gate evaluation record from memory or disk."""
        latest_path = self.gate_state_dir / "latest.json"
        if latest_path.is_file():
            return json.loads(latest_path.read_text(encoding="utf-8"))
        if self._records:
            last_key = list(self._records.keys())[-1]
            return self._records[last_key]
        return None

    def evaluate(
        self,
        brief: DailyBrief,
        critical_failures: list[str] | None = None,
        data_is_fresh: bool | None = None,
    ) -> dict[str, Any]:
        """Run Gate 1 auto-checks on DailyBrief and prepare Gate 2 human approval & Telegram payload."""
        brief_id = f"brief-{brief.date}"
        blocking_reasons: list[str] = []
        warnings: list[str] = list(brief.warnings)

        fresh = (
            data_is_fresh
            if data_is_fresh is not None
            else is_data_fresh(
                brief.trend.symbol,
                max_age_minutes=int(self.max_data_age_hours * 60),
                base_dir=self.raw_market_dir,
            )
        )
        if not fresh:
            blocking_reasons.append(
                f"Market data for {brief.trend.symbol} is stale or missing (>{self.max_data_age_hours:.1f}h)."
            )

        crit = list(critical_failures or [])
        if crit:
            blocking_reasons.append(f"Critical agent failure(s): {'; '.join(crit)}")

        if brief.confidence <= self.min_confidence:
            blocking_reasons.append(
                f"Overall confidence {brief.confidence} is <= minimum {self.min_confidence}."
            )

        # Optional warning (not block) when trend and sentiment contradict
        t_lbl = brief.trend.trend.upper()
        s_lbl = brief.sentiment.overall_sentiment.upper()
        if (t_lbl == "BULLISH" and s_lbl == "NEGATIVE") or (t_lbl == "BEARISH" and s_lbl == "POSITIVE"):
            warnings.append(f"Trend ({t_lbl}) and news sentiment ({s_lbl}) are contradictory.")

        gate1_passed = len(blocking_reasons) == 0
        if gate1_passed:
            gate2_status = "PENDING_HUMAN_APPROVAL"
            logger.info(
                "Gate 1 PASSED for %s; Gate 2 human approval would be needed before execution.",
                brief_id,
            )
        else:
            gate2_status = "BLOCKED_GATE_1"
            logger.warning("Gate 1 BLOCKED %s: %s", brief_id, "; ".join(blocking_reasons))

        telegram_payload = {
            "brief_id": brief_id,
            "date": brief.date,
            "title": f"LVHub Daily Brief ({brief.date}) — {brief.trend.symbol} {brief.trend.trend}",
            "gate1_passed": gate1_passed,
            "gate2_status": gate2_status,
            "confidence": brief.confidence,
            "synthesis": brief.synthesis,
            "recommendations": brief.recommendations,
            "warnings": warnings,
            "sent": False,
        }

        record = {
            "brief_id": brief_id,
            "date": brief.date,
            "gate1_passed": gate1_passed,
            "blocking_reasons": blocking_reasons,
            "warnings": warnings,
            "gate2_status": gate2_status,
            "reviewed_by": None,
            "reviewed_at": None,
            "rejection_reason": None,
            "telegram_payload": telegram_payload,
            "evaluated_at": datetime.now(UTC).isoformat(),
        }
        self._persist_record(brief_id, record)
        return record

    def approve(self, brief_id: str, reviewer: str = "human") -> dict[str, Any]:
        """Approve a Gate-1-passed DailyBrief for execution."""
        record = self._load_record(brief_id)
        if not record["gate1_passed"]:
            raise ValueError(f"Cannot approve {brief_id}: Gate 1 failed ({record['blocking_reasons']})")
        record["gate2_status"] = "APPROVED"
        record["reviewed_by"] = reviewer
        record["reviewed_at"] = datetime.now(UTC).isoformat()
        self._persist_record(brief_id, record)
        logger.info("Gate 2 APPROVED %s by %s", brief_id, reviewer)
        return record

    def reject(self, brief_id: str, reason: str, reviewer: str = "human") -> dict[str, Any]:
        """Reject a DailyBrief at Gate 2 with a reason."""
        record = self._load_record(brief_id)
        record["gate2_status"] = "REJECTED"
        record["reviewed_by"] = reviewer
        record["reviewed_at"] = datetime.now(UTC).isoformat()
        record["rejection_reason"] = reason
        self._persist_record(brief_id, record)
        logger.info("Gate 2 REJECTED %s by %s: %s", brief_id, reviewer, reason)
        return record


__all__ = ["ReleaseGate", "ReleaseGateV2"]
