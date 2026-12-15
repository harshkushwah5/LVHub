"""Core module tests (config, database, and structured logging)."""

from __future__ import annotations

import json
import logging
from pathlib import Path

from src.core.config import Settings
from src.core.database import SharedResearchCore
from src.core.logging import JsonFormatter, configure_logging, get_logger
from src.monitoring.health_monitor import HealthMonitor


def test_core_config_loads_project_settings_yaml() -> None:
    cfg = Settings.from_env(yaml_path=Path("config/settings.yaml"), dotenv_path=Path("nonexistent.env"))
    assert cfg.app_name == "lvtrade-research"
    assert cfg.min_sample_size == 20


def test_core_database_and_logging_json_formatter() -> None:
    configure_logging(level="INFO", json_format=True)
    logger = get_logger("lvhub.test")
    record = logger.makeRecord("lvhub.test", logging.INFO, __file__, 1, "hello", (), None)
    parsed = json.loads(JsonFormatter().format(record))
    assert parsed["level"] == "INFO"
    assert parsed["message"] == "hello"

    core = SharedResearchCore(health_monitor=HealthMonitor())
    assert core.has_persistence is False
