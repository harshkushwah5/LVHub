"""Production logging configuration with human-readable console and rotating JSON file logs."""

from __future__ import annotations

import json
import logging
from contextvars import ContextVar
from datetime import UTC, datetime
from logging.handlers import RotatingFileHandler
from pathlib import Path
from typing import Any, ClassVar

request_id_var: ContextVar[str] = ContextVar("request_id", default="-")


def set_request_id(request_id: str) -> None:
    """Bind a correlation/request_id to the current async/thread context."""
    request_id_var.set(request_id)


def get_request_id() -> str:
    """Return the active request_id for logging."""
    return request_id_var.get()


class StructuredJsonFormatter(logging.Formatter):
    """JSON formatter emitting timestamp, level, module, message, request_id, and extra."""

    _RESERVED: ClassVar[frozenset[str]] = frozenset({
        "name",
        "msg",
        "args",
        "levelname",
        "levelno",
        "pathname",
        "filename",
        "module",
        "exc_info",
        "exc_text",
        "stack_info",
        "lineno",
        "funcName",
        "created",
        "msecs",
        "relativeCreated",
        "thread",
        "threadName",
        "processName",
        "process",
        "message",
        "asctime",
        "taskName",
    })

    def format(self, record: logging.LogRecord) -> str:
        extra: dict[str, Any] = {
            k: v for k, v in record.__dict__.items() if k not in self._RESERVED and not k.startswith("_")
        }
        payload: dict[str, Any] = {
            "timestamp": datetime.now(UTC).isoformat(),
            "level": record.levelname,
            "module": record.module,
            "logger": record.name,
            "request_id": get_request_id(),
            "message": record.getMessage(),
            "extra": extra,
        }
        if record.exc_info:
            payload["exception"] = self.formatException(record.exc_info)
        return json.dumps(payload, default=str)


def configure_production_logging(
    level: str = "INFO",
    log_file: str | Path = Path("logs/lvhub.log"),
    max_bytes: int = 10 * 1024 * 1024,
    backup_count: int = 5,
) -> logging.Logger:
    """Configure root logger with human-readable console and 10MB rotating JSON file."""
    root = logging.getLogger()
    root.setLevel(getattr(logging, level.upper(), logging.INFO))

    if not any(
        isinstance(h, logging.StreamHandler) and not isinstance(h, RotatingFileHandler) for h in root.handlers
    ):
        console = logging.StreamHandler()
        console.setFormatter(logging.Formatter("%(asctime)s | %(levelname)s | %(module)s | %(message)s"))
        root.addHandler(console)

    log_path = Path(log_file)
    log_path.parent.mkdir(parents=True, exist_ok=True)
    resolved = str(log_path.resolve())
    if not any(
        isinstance(h, RotatingFileHandler) and getattr(h, "baseFilename", None) == resolved
        for h in root.handlers
    ):
        file_handler = RotatingFileHandler(
            log_path,
            maxBytes=max_bytes,
            backupCount=backup_count,
            encoding="utf-8",
        )
        file_handler.setFormatter(StructuredJsonFormatter())
        root.addHandler(file_handler)

    return root
