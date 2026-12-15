"""Shared configuration management for LVTrade-Research (YAML + .env + environment variables)."""

from __future__ import annotations

import os
from functools import lru_cache
from pathlib import Path
from typing import Any

from pydantic import BaseModel, Field, field_validator


def _parse_dotenv(dotenv_path: Path) -> dict[str, str]:
    """Parse a .env file into a key-value dictionary without mutating os.environ."""
    values: dict[str, str] = {}
    if not dotenv_path.is_file():
        return values
    for raw_line in dotenv_path.read_text(encoding="utf-8").splitlines():
        line = raw_line.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        key, val = line.split("=", 1)
        key = key.strip()
        val = val.strip().strip('"').strip("'")
        if key:
            values[key] = val
    return values


def _coerce_yaml_scalar(raw: str) -> Any:
    """Convert a simple YAML scalar string to bool, int, float, or str."""
    lower = raw.lower()
    if lower in ("true", "yes"):
        return True
    if lower in ("false", "no"):
        return False
    if lower in ("null", "none", "~"):
        return None
    try:
        return int(raw)
    except ValueError:
        pass
    try:
        return float(raw)
    except ValueError:
        pass
    return raw.strip('"').strip("'")


def _parse_yaml_file(yaml_path: Path) -> dict[str, Any]:
    """Load flat or one-level nested YAML settings, using PyYAML if available."""
    if not yaml_path.is_file():
        return {}
    text = yaml_path.read_text(encoding="utf-8")
    try:
        import yaml  # type: ignore[import-untyped]

        loaded = yaml.safe_load(text)
        return loaded if isinstance(loaded, dict) else {}
    except ImportError:
        pass

    # Lightweight fallback parser for simple key: value YAML files
    parsed: dict[str, Any] = {}
    for raw_line in text.splitlines():
        stripped = raw_line.strip()
        if not stripped or stripped.startswith("#") or ":" not in stripped:
            continue
        key, val = stripped.split(":", 1)
        key = key.strip()
        val = val.strip()
        if val:
            parsed[key] = _coerce_yaml_scalar(val)
    return parsed


class Settings(BaseModel):
    """Runtime settings loaded from YAML, .env, and environment variables."""

    app_name: str = Field(default="lvtrade-research")
    app_env: str = Field(default="development")
    app_version: str = Field(default="0.1.0")
    log_level: str = Field(default="INFO")

    api_host: str = Field(default="0.0.0.0")
    api_port: int = Field(default=8000, ge=1, le=65535)

    data_dir: Path = Field(default=Path("data"))
    raw_data_dir: Path = Field(default=Path("data/raw"))
    processed_data_dir: Path = Field(default=Path("data/processed"))
    models_dir: Path = Field(default=Path("data/models"))
    lvhub_db_path: Path = Field(default=Path("data/lvhub_research.db"))
    database_url: str = Field(default="")
    lvtrade_db_path: Path = Field(default=Path("D:/harsh/Trade tool/data/trades.db"))
    feedback_db_path: Path = Field(default=Path("data/feedback/feedback.db"))
    lvtrade_env_path: Path = Field(default=Path("D:/harsh/Trade tool/.env"))
    lvtrade_reports_dir: Path = Field(default=Path("D:/harsh/Trade tool/reports"))

    market_symbols: list[str] = Field(
        default_factory=lambda: ["NIFTY", "BANKNIFTY", "FINNIFTY", "IT", "PHARMA"]
    )
    news_queries: list[str] = Field(
        default_factory=lambda: ["NSE market today", "NIFTY outlook", "Indian stock market"]
    )
    pipeline_schedule_hour: int = Field(default=16, ge=0, le=23)
    pipeline_schedule_minute: int = Field(default=0, ge=0, le=59)

    @field_validator("market_symbols", "news_queries", mode="before")
    @classmethod
    def _split_csv_list(cls, value: Any) -> Any:
        if isinstance(value, str):
            return [item.strip() for item in value.split(",") if item.strip()]
        return value

    queue_backend: str = Field(default="memory")
    queue_serializer: str = Field(default="json")
    kafka_bootstrap_servers: str = Field(default="localhost:9092")
    kafka_topic_signals: str = Field(default="research.signals.v1")
    kafka_topic_risk_alerts: str = Field(default="research.risk.alerts.v1")
    kafka_topic_market_events: str = Field(default="bot.market.events.v1")

    default_signal_ttl_seconds: int = Field(default=300, ge=1)
    max_position_fraction: float = Field(default=0.20, gt=0.0, le=1.0)
    kelly_fraction: float = Field(default=0.25, gt=0.0, le=1.0)
    risk_free_rate: float = Field(default=0.04, ge=0.0, le=0.5)
    confidence_level: float = Field(default=0.95, gt=0.5, lt=0.999)

    min_sample_size: int = Field(default=20, ge=1)
    min_significance_p_value: float = Field(default=0.05, gt=0.0, le=1.0)

    bot_shared_api_key: str = Field(default="dev-shared-secret-change-me")

    tavily_api_key: str = Field(default="")
    tavily_base_url: str = Field(default="https://api.tavily.com")
    tavily_timeout_seconds: float = Field(default=10.0, gt=0.0)
    tavily_cache_ttl_seconds: int = Field(default=300, ge=0)
    tavily_max_results: int = Field(default=8, ge=1, le=20)

    openai_api_key: str = Field(default="")
    openai_model: str = Field(default="gpt-4o-mini")
    openai_timeout_seconds: float = Field(default=20.0, gt=0.0)

    telegram_bot_token: str = Field(default="")
    telegram_chat_id: str = Field(default="")

    @classmethod
    def from_env(
        cls,
        yaml_path: str | Path | None = None,
        dotenv_path: str | Path | None = None,
    ) -> Settings:
        """Build settings with precedence: os.environ > .env > YAML > field defaults."""
        resolved_yaml = Path(yaml_path or os.getenv("LVHUB_CONFIG_FILE", "config/settings.yaml"))
        resolved_dotenv = Path(dotenv_path or ".env")

        merged: dict[str, Any] = {}

        # 1. YAML defaults (lowest file precedence)
        yaml_data = _parse_yaml_file(resolved_yaml)
        for key, value in yaml_data.items():
            norm_key = key.lower()
            if norm_key in cls.model_fields:
                merged[norm_key] = value

        # 2. .env overrides YAML
        dotenv_data = _parse_dotenv(resolved_dotenv)
        for field_name in cls.model_fields:
            env_key = field_name.upper()
            if env_key in dotenv_data and dotenv_data[env_key] != "":
                merged[field_name] = dotenv_data[env_key]

        # 3. Process environment overrides .env and YAML
        for field_name in cls.model_fields:
            env_key = field_name.upper()
            if env_key in os.environ:
                merged[field_name] = os.environ[env_key]

        return cls.model_validate(merged)


@lru_cache(maxsize=1)
def get_settings() -> Settings:
    """Return cached application settings instance."""
    return Settings.from_env()
