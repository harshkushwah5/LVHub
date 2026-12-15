"""System-wide health check evaluating pipeline, APIs, database, and Telegram."""

from __future__ import annotations

import json
import sqlite3
import time
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

from src.core.circuit_breaker import CircuitBreakerRegistry, CircuitState, get_circuit_registry
from src.core.config import Settings, get_settings
from src.data_ingestion.storage import is_data_fresh
from src.monitoring.metrics import MetricsCollector

_PROCESS_START_MONO = time.monotonic()


def _parse_dt(raw: str | None) -> datetime | None:
    if not raw:
        return None
    try:
        dt = datetime.fromisoformat(raw.replace("Z", "+00:00"))
        return dt if dt.tzinfo else dt.replace(tzinfo=UTC)
    except ValueError:
        return None


def _evaluate_api_component(
    service: str,
    registry: CircuitBreakerRegistry,
    metrics: MetricsCollector | None,
    now: datetime,
    last_success_times: dict[str, datetime] | None = None,
) -> dict[str, Any]:
    cb = registry.get(service)
    cb_status = cb.status()
    state_str = cb_status["state"]

    last_success: datetime | None = (last_success_times or {}).get(service)
    error_rate = 0.0
    if metrics is not None:
        calls = metrics.get_total("api_calls_total", {"service": service}, hours=24)
        errs = metrics.get_total("api_errors_total", {"service": service}, hours=24)
        error_rate = round(errs / calls, 4) if calls > 0 else 0.0

    status = "HEALTHY"
    reasons: list[str] = []
    if state_str == CircuitState.OPEN.value:
        status = "UNHEALTHY"
        reasons.append("circuit OPEN")
    elif state_str == CircuitState.HALF_OPEN.value:
        status = "DEGRADED"
        reasons.append("circuit HALF_OPEN")

    if error_rate > 0.50:
        status = "UNHEALTHY"
        reasons.append(f"error_rate={error_rate:.0%} > 50%")

    if last_success is not None and (now - last_success).total_seconds() > 3600.0:
        status = "UNHEALTHY"
        reasons.append("last success > 1 hour ago")

    return {
        "status": status,
        "circuit_state": state_str,
        "last_success": last_success.isoformat() if last_success else None,
        "error_rate": error_rate,
        "reasons": reasons,
    }


def get_system_health(
    settings: Settings | None = None,
    metrics: MetricsCollector | None = None,
    registry: CircuitBreakerRegistry | None = None,
    now: datetime | None = None,
    last_success_times: dict[str, datetime] | None = None,
) -> dict[str, Any]:
    """Evaluate overall (HEALTHY/DEGRADED/UNHEALTHY) and per-component health."""
    cfg = settings or get_settings()
    reg = registry or get_circuit_registry()
    ref_now = now or datetime.now(UTC)

    # 1. Data pipeline
    state_path = Path(cfg.data_dir) / "pipeline_state.json"
    last_run_at: str | None = None
    pipeline_status = "HEALTHY"
    pipeline_reasons: list[str] = []
    if state_path.is_file():
        try:
            st = json.loads(state_path.read_text(encoding="utf-8"))
            last_run_at = st.get("updated_at") or st.get("started_at")
            if st.get("status") == "FAILED":
                pipeline_status = "UNHEALTHY"
                pipeline_reasons.append("last pipeline run FAILED")
            elif st.get("status") == "PARTIAL":
                pipeline_status = "DEGRADED"
                pipeline_reasons.append("last pipeline run PARTIAL")
        except Exception:
            pipeline_status = "DEGRADED"
    fresh_nifty = is_data_fresh(
        cfg.market_symbols[0] if cfg.market_symbols else "NIFTY",
        max_age_minutes=24 * 60,
        base_dir=Path(cfg.data_dir) / "raw" / "market",
        now=ref_now,
    )

    components: dict[str, dict[str, Any]] = {
        "data_pipeline": {
            "status": pipeline_status,
            "last_run": last_run_at,
            "data_fresh": fresh_nifty,
            "reasons": pipeline_reasons,
        },
        "angel_api": _evaluate_api_component("angel", reg, metrics, ref_now, last_success_times),
        "tavily_api": _evaluate_api_component("tavily", reg, metrics, ref_now, last_success_times),
        "openai_api": _evaluate_api_component("openai", reg, metrics, ref_now, last_success_times),
    }

    # 5. Database
    db_path = Path(cfg.lvhub_db_path)
    db_readable = True
    db_size = 0
    if db_path.is_file():
        db_size = db_path.stat().st_size
        try:
            with sqlite3.connect(str(db_path), timeout=2.0) as conn:
                conn.execute("SELECT 1").fetchone()
        except Exception:
            db_readable = False
    components["database"] = {
        "status": "HEALTHY" if db_readable else "UNHEALTHY",
        "readable": db_readable,
        "size_bytes": db_size,
        "postgres_configured": bool(cfg.database_url),
        "reasons": [] if db_readable else ["database unreadable"],
    }

    # 6. Telegram
    tg_enabled = bool(cfg.telegram_bot_token and cfg.telegram_chat_id)
    last_sent = None
    if metrics is not None:
        recent_tg = metrics.get_recent("telegram_messages_sent", limit=1)
        if recent_tg:
            last_sent = recent_tg[0]["recorded_at"]
    components["telegram"] = {
        "status": "HEALTHY",
        "enabled": tg_enabled,
        "last_sent": last_sent,
        "reasons": [],
    }

    unhealthy_count = sum(1 for c in components.values() if c["status"] == "UNHEALTHY")
    degraded_count = sum(1 for c in components.values() if c["status"] == "DEGRADED")

    if unhealthy_count >= 2:
        overall = "UNHEALTHY"
    elif unhealthy_count >= 1 or degraded_count >= 1:
        overall = "DEGRADED"
    else:
        overall = "HEALTHY"

    return {
        "overall_status": overall,
        "uptime_seconds": round(time.monotonic() - _PROCESS_START_MONO, 2),
        "checked_at": ref_now.isoformat(),
        "components": components,
    }
