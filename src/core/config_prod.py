"""Environment-aware dev/prod configuration loader (LVHUB_ENV=dev|prod)."""

from __future__ import annotations

import os
from pathlib import Path
from typing import Any

from pydantic import Field

from src.config import Settings


class EnvironmentConfig(Settings):
    """Settings profile switching defaults based on LVHUB_ENV (dev vs prod)."""

    lvhub_env: str = Field(default="dev")
    telegram_enabled: bool = Field(default=False)


DEV_DEFAULTS: dict[str, Any] = {
    "lvhub_env": "dev",
    "app_env": "development",
    "log_level": "DEBUG",
    "telegram_enabled": False,
    "data_dir": Path("data"),
    "api_host": "127.0.0.1",
    "api_port": 8000,
}

PROD_DEFAULTS: dict[str, Any] = {
    "lvhub_env": "prod",
    "app_env": "production",
    "log_level": "INFO",
    "telegram_enabled": True,
    "data_dir": Path("/opt/lvhub/data"),
    "api_host": "0.0.0.0",
    "api_port": 8000,
}


def load_env_config(env: str | None = None) -> EnvironmentConfig:
    """Load dev or prod configuration with process environment variable overrides."""
    resolved_env = (env or os.getenv("LVHUB_ENV", "dev")).strip().lower()
    if resolved_env not in ("dev", "prod"):
        raise ValueError(f"Invalid LVHUB_ENV '{resolved_env}'; expected 'dev' or 'prod'")

    base = dict(PROD_DEFAULTS if resolved_env == "prod" else DEV_DEFAULTS)

    # Allow explicit env var overrides on top of profile defaults
    for field_name in EnvironmentConfig.model_fields:
        env_key = field_name.upper()
        if env_key in os.environ:
            base[field_name] = os.environ[env_key]

    return EnvironmentConfig.model_validate(base)
