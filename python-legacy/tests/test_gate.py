"""Release Gate tests via src.gate.release_gate."""

from __future__ import annotations

from src.gate.release_gate import ReleaseGate
from src.messaging.event_bus import InMemoryEventBus
from src.monitoring.health_monitor import HealthMonitor


def test_gate_statistical_significance_rejection() -> None:
    gate = ReleaseGate(
        event_bus=InMemoryEventBus(),
        health_monitor=HealthMonitor(),
        min_sample_size=20,
        max_p_value=0.05,
    )
    ok, reasons = gate.evaluate_statistical_quality(sample_size=25, win_rate=0.52)
    assert ok is False
    assert any("not statistically significant" in r.lower() for r in reasons)
