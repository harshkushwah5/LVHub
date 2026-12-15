"""Pipeline state machine with crash recovery, step checkpointing, and file-lock concurrency guard."""

from __future__ import annotations

import json
import os
from datetime import UTC, datetime
from enum import Enum
from pathlib import Path
from typing import Any
from uuid import uuid4


class PipelineStatus(str, Enum):
    IDLE = "IDLE"
    RUNNING = "RUNNING"
    COMPLETED = "COMPLETED"
    FAILED = "FAILED"
    PARTIAL = "PARTIAL"


class DuplicateRunError(RuntimeError):
    """Raised when a pipeline run is attempted while another run holds the lock."""


class PipelineStateMachine:
    """Persists pipeline state to data/pipeline_state.json with crash recovery and file lock."""

    def __init__(
        self,
        state_path: str | Path = Path("data/pipeline_state.json"),
        lock_path: str | Path = Path("data/pipeline.lock"),
    ) -> None:
        self.state_path = Path(state_path)
        self.lock_path = Path(lock_path)
        self._lock_held = False
        self.state: dict[str, Any] = self._load_or_init()

    def _load_or_init(self) -> dict[str, Any]:
        if self.state_path.is_file():
            try:
                return json.loads(self.state_path.read_text(encoding="utf-8"))
            except Exception:
                pass
        return {
            "status": PipelineStatus.IDLE.value,
            "run_id": None,
            "date": None,
            "completed_steps": [],
            "step_outputs": {},
            "errors": [],
            "started_at": None,
            "updated_at": None,
        }

    def _persist(self) -> None:
        self.state["updated_at"] = datetime.now(UTC).isoformat()
        self.state_path.parent.mkdir(parents=True, exist_ok=True)
        self.state_path.write_text(json.dumps(self.state, indent=2), encoding="utf-8")

    def was_interrupted(self) -> bool:
        """Return True if the previous persisted run was left in RUNNING state."""
        return self.state.get("status") == PipelineStatus.RUNNING.value

    def acquire_lock(self) -> None:
        """Acquire exclusive file lock to prevent duplicate concurrent runs."""
        self.lock_path.parent.mkdir(parents=True, exist_ok=True)
        try:
            fd = os.open(str(self.lock_path), os.O_CREAT | os.O_EXCL | os.O_WRONLY)
            os.write(fd, f"{os.getpid()}\n".encode("ascii"))
            os.close(fd)
            self._lock_held = True
        except FileExistsError as exc:
            raise DuplicateRunError(f"Pipeline lock already held: {self.lock_path}") from exc

    def release_lock(self) -> None:
        """Release the pipeline lock file if held."""
        if self._lock_held and self.lock_path.is_file():
            self.lock_path.unlink(missing_ok=True)
        self._lock_held = False

    def start_run(
        self,
        run_date: str,
        run_id: str | None = None,
        resume: bool = True,
    ) -> dict[str, Any]:
        """Begin or resume a pipeline run under file lock."""
        self.acquire_lock()
        can_resume = (
            resume
            and self.state.get("date") == run_date
            and self.state.get("status")
            in (PipelineStatus.RUNNING.value, PipelineStatus.FAILED.value, PipelineStatus.PARTIAL.value)
        )
        if not can_resume:
            self.state = {
                "status": PipelineStatus.RUNNING.value,
                "run_id": run_id or str(uuid4()),
                "date": run_date,
                "completed_steps": [],
                "step_outputs": {},
                "errors": [],
                "started_at": datetime.now(UTC).isoformat(),
                "updated_at": None,
            }
        else:
            self.state["status"] = PipelineStatus.RUNNING.value
            if run_id:
                self.state["run_id"] = run_id
        self._persist()
        return dict(self.state)

    def is_step_completed(self, step_name: str) -> bool:
        """Return True if `step_name` was already completed in the current/resumed run."""
        return step_name in (self.state.get("completed_steps") or [])

    def get_step_output(self, step_name: str) -> Any:
        """Return cached output for a previously completed step."""
        return (self.state.get("step_outputs") or {}).get(step_name)

    def mark_step_completed(self, step_name: str, output: Any = None) -> None:
        """Record a step as completed and persist state."""
        steps: list[str] = list(self.state.get("completed_steps") or [])
        if step_name not in steps:
            steps.append(step_name)
        self.state["completed_steps"] = steps
        if output is not None:
            outputs = dict(self.state.get("step_outputs") or {})
            outputs[step_name] = output
            self.state["step_outputs"] = outputs
        self._persist()

    def finish_run(
        self,
        status: PipelineStatus = PipelineStatus.COMPLETED,
        errors: list[str] | None = None,
    ) -> dict[str, Any]:
        """Finalize run status, persist, and release lock."""
        self.state["status"] = status.value
        if errors is not None:
            self.state["errors"] = list(errors)
        self._persist()
        self.release_lock()
        return dict(self.state)
