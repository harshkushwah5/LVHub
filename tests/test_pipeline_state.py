"""Tests for PipelineStateMachine persistence, crash recovery, lock, and structured logging."""

from __future__ import annotations

import json
import logging
from pathlib import Path

import pytest

from src.core.logging_config import StructuredJsonFormatter, configure_production_logging, set_request_id
from src.core.pipeline_state import DuplicateRunError, PipelineStateMachine, PipelineStatus


def test_pipeline_state_persistence_recovery_and_duplicate_lock(tmp_path: Path) -> None:
    state_file = tmp_path / "pipeline_state.json"
    lock_file = tmp_path / "pipeline.lock"

    sm = PipelineStateMachine(state_path=state_file, lock_path=lock_file)
    sm.start_run("2026-12-15", run_id="run-1")
    sm.mark_step_completed("data_pipeline", {"status": "success"})

    # Duplicate concurrent run must be rejected while lock is held
    sm_concurrent = PipelineStateMachine(state_path=state_file, lock_path=lock_file)
    with pytest.raises(DuplicateRunError):
        sm_concurrent.start_run("2026-12-15")

    # Simulate crash: release lock manually without finishing run
    sm.release_lock()
    sm_recovered = PipelineStateMachine(state_path=state_file, lock_path=lock_file)
    assert sm_recovered.was_interrupted() is True

    sm_recovered.start_run("2026-12-15", resume=True)
    assert sm_recovered.is_step_completed("data_pipeline") is True
    assert sm_recovered.get_step_output("data_pipeline") == {"status": "success"}

    sm_recovered.mark_step_completed("trend_agent", {"trend": "BULLISH"})
    final = sm_recovered.finish_run(PipelineStatus.COMPLETED)
    assert final["status"] == "COMPLETED"
    assert not lock_file.exists()


def test_structured_logging_config_with_request_id(tmp_path: Path) -> None:
    log_path = tmp_path / "logs" / "lvhub.log"
    configure_production_logging(level="INFO", log_file=log_path)
    set_request_id("req-abc-123")

    formatter = StructuredJsonFormatter()
    rec = logging.getLogger("lvhub.test").makeRecord(
        "lvhub.test", logging.INFO, __file__, 1, "pipeline step ok", (), None, extra={"step": "trend"}
    )
    parsed = json.loads(formatter.format(rec))
    assert parsed["level"] == "INFO"
    assert parsed["request_id"] == "req-abc-123"
    assert parsed["message"] == "pipeline step ok"
    assert parsed["extra"]["step"] == "trend"
