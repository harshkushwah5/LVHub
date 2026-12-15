"""Tests for ReleaseGateV2 Gate 1 auto-checks and Gate 2 approve/reject."""

from __future__ import annotations

from pathlib import Path

import pytest

from src.gate.release_gate import ReleaseGateV2
from src.schemas.daily_brief import DailyBrief
from src.schemas.sentiment import SentimentReport
from src.schemas.trend import TrendReport


def _make_brief(
    trend_lbl: str = "BULLISH",
    sent_lbl: str = "POSITIVE",
    confidence: int = 80,
) -> DailyBrief:
    return DailyBrief(
        date="2026-12-15",
        trend=TrendReport(
            "NIFTY", "2026-12-15", trend_lbl, confidence, 24500.0, 24200.0, 62.0, 110.0, 25.0, 12.0, "ok"
        ),
        sentiment=SentimentReport("2026-12-15", sent_lbl, 0.5, 4, [], [], {}, "STABLE", "ok"),
        feedback={"total_trades": 5, "net_pnl": 500.0},
        synthesis="Bullish setup.",
        recommendations=["Trade long setups"],
        confidence=confidence,
        warnings=[],
    )


def test_release_gate_v2_stale_and_low_confidence_rejection(tmp_path: Path) -> None:
    gate = ReleaseGateV2(
        raw_market_dir=tmp_path / "market",
        gate_state_dir=tmp_path / "gate",
    )

    # Stale / missing data rejected
    stale = gate.evaluate(_make_brief(), data_is_fresh=False)
    assert stale["gate1_passed"] is False
    assert stale["gate2_status"] == "BLOCKED_GATE_1"
    assert any("stale" in r.lower() for r in stale["blocking_reasons"])

    with pytest.raises(ValueError):
        gate.approve(stale["brief_id"])

    # Low confidence (<= 30) rejected
    low_conf = gate.evaluate(_make_brief(confidence=25), data_is_fresh=True)
    assert low_conf["gate1_passed"] is False
    assert any("confidence" in r.lower() for r in low_conf["blocking_reasons"])

    # Critical agent failure rejected
    crit = gate.evaluate(_make_brief(), critical_failures=["trend_agent: timeout"], data_is_fresh=True)
    assert crit["gate1_passed"] is False


def test_release_gate_v2_contradiction_warning_and_gate2_approve_reject(tmp_path: Path) -> None:
    gate = ReleaseGateV2(
        raw_market_dir=tmp_path / "market",
        gate_state_dir=tmp_path / "gate",
    )
    # Contradictory trend & sentiment -> warning only, still passes Gate 1
    res = gate.evaluate(
        _make_brief(trend_lbl="BULLISH", sent_lbl="NEGATIVE", confidence=75), data_is_fresh=True
    )
    assert res["gate1_passed"] is True
    assert res["gate2_status"] == "PENDING_HUMAN_APPROVAL"
    assert any("contradictory" in w.lower() for w in res["warnings"])
    assert res["telegram_payload"]["sent"] is False

    approved = gate.approve(res["brief_id"], reviewer="harsh")
    assert approved["gate2_status"] == "APPROVED"

    rejected = gate.reject(res["brief_id"], reason="Wait for expiry", reviewer="harsh")
    assert rejected["gate2_status"] == "REJECTED"
    assert rejected["rejection_reason"] == "Wait for expiry"
