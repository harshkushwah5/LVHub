"""Tests for dev vs prod config loading and environment variable overrides."""

from __future__ import annotations

from pathlib import Path

import pytest

from src.core.config_prod import load_env_config


def test_dev_and_prod_profile_defaults(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.delenv("LVHUB_ENV", raising=False)
    monkeypatch.delenv("LOG_LEVEL", raising=False)
    monkeypatch.delenv("DATA_DIR", raising=False)

    dev = load_env_config("dev")
    assert dev.lvhub_env == "dev"
    assert dev.log_level == "DEBUG"
    assert dev.telegram_enabled is False
    assert dev.data_dir == Path("data")
    assert dev.api_host == "127.0.0.1"
    assert dev.api_port == 8000

    prod = load_env_config("prod")
    assert prod.lvhub_env == "prod"
    assert prod.log_level == "INFO"
    assert prod.telegram_enabled is True
    assert prod.data_dir == Path("/opt/lvhub/data")
    assert prod.api_host == "0.0.0.0"
    assert prod.api_port == 8000


def test_env_variable_overrides_and_invalid_env(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("LVHUB_ENV", "prod")
    monkeypatch.setenv("LOG_LEVEL", "WARNING")
    monkeypatch.setenv("API_PORT", "9000")

    cfg = load_env_config()
    assert cfg.lvhub_env == "prod"
    assert cfg.log_level == "WARNING"
    assert cfg.api_port == 9000

    with pytest.raises(ValueError):
        load_env_config("staging")
