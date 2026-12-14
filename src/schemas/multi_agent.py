"""Pydantic v2 schemas for Architecture Blueprint v2 (Single output path, Release Gate, Closed feedback loop)."""

from __future__ import annotations

from datetime import datetime
from enum import Enum
from typing import Any
from uuid import uuid4

from pydantic import BaseModel, ConfigDict, Field

from src.schemas.contracts import (
    ActionRecommendation,
    NewsItem,
    OHLCVBar,
    TradeRecord,
    utc_now,
)


class AgentHealthStatus(str, Enum):
    HEALTHY = "healthy"
    DEGRADED = "degraded"
    UNHEALTHY = "unhealthy"


class ComponentRole(str, Enum):
    MANAGER = "manager"
    AGENT = "agent"
    GATE = "gate"
    CORE = "core"


class ApprovalStatus(str, Enum):
    PENDING_APPROVAL = "pending_approval"
    APPROVED = "approved"
    REJECTED = "rejected"
    BLOCKED_DATA_QUALITY = "blocked_data_quality"


class DataFreshnessReport(BaseModel):
    """Freshness and completeness status for a Shared Research Core data source."""

    source: str
    last_updated: datetime | None = None
    age_seconds: float | None = Field(default=None, ge=0.0)
    is_fresh: bool
    missing_fields: list[str] = Field(default_factory=list)
    missing_data_detected: bool = False


class SharedCoreQualityStatus(BaseModel):
    """Live data-quality status published by Shared Research Core and enforced by Release Gate."""

    freshness_ok: bool
    completeness_ok: bool
    source_health_ok: bool
    feedback_connected: bool
    passed: bool
    blocking_reasons: list[str] = Field(default_factory=list)
    data_freshness: list[DataFreshnessReport] = Field(default_factory=list)
    evaluated_at: datetime = Field(default_factory=utc_now)


class ComponentHealth(BaseModel):
    """Runtime health snapshot for Manager, Agents, Release Gate, or Shared Core."""

    name: str
    role: ComponentRole
    status: AgentHealthStatus = AgentHealthStatus.HEALTHY
    last_heartbeat: datetime = Field(default_factory=utc_now)
    latency_ms: float = Field(default=0.0, ge=0.0)
    error_count: int = Field(default=0, ge=0)
    details: str = Field(default="ok")


class HealthAlert(BaseModel):
    """Alert emitted by Health Monitor toward User Portal."""

    alert_id: str = Field(default_factory=lambda: str(uuid4()))
    component: str
    severity: str = Field(pattern="^(info|warning|critical)$")
    message: str
    created_at: datetime = Field(default_factory=utc_now)


class HealthMonitorSnapshot(BaseModel):
    """Aggregated platform health and data freshness state."""

    overall_status: AgentHealthStatus
    components: list[ComponentHealth] = Field(default_factory=list)
    data_freshness: list[DataFreshnessReport] = Field(default_factory=list)
    alerts: list[HealthAlert] = Field(default_factory=list)
    checked_at: datetime = Field(default_factory=utc_now)


class AuditLogEntry(BaseModel):
    """Immutable append-only execution & decision trace for Log & Audit."""

    model_config = ConfigDict(frozen=True)

    audit_id: str = Field(default_factory=lambda: str(uuid4()))
    correlation_id: str
    actor: str
    action: str
    data_sources_used: tuple[str, ...] = Field(default_factory=tuple)
    decision_summary: str
    duration_ms: float = Field(ge=0.0)
    success: bool = True
    timestamp: datetime = Field(default_factory=utc_now)


class AuditInsight(BaseModel):
    """Immutable audit report delivered to the User Portal (never fed to Research Manager)."""

    total_events: int = Field(ge=0)
    success_rate: float = Field(ge=0.0, le=1.0)
    avg_duration_ms: float = Field(ge=0.0)
    top_actors: dict[str, int] = Field(default_factory=dict)
    data_usage_counts: dict[str, int] = Field(default_factory=dict)
    anomalies: list[str] = Field(default_factory=list)
    recommendations: list[str] = Field(default_factory=list)


class BacktestRequest(BaseModel):
    """Request payload for the Strategy Testing Agent."""

    symbol: str = Field(min_length=1)
    timeframe: str = Field(default="1h")
    bars: list[OHLCVBar] = Field(min_length=30)
    fast_span: int = Field(default=8, ge=2, le=50)
    slow_span: int = Field(default=21, ge=5, le=200)
    initial_capital: float = Field(default=100_000.0, gt=0.0)
    fee_bps: float = Field(default=10.0, ge=0.0, le=100.0)
    stop_loss_pct: float | None = Field(default=0.03, gt=0.0, lt=0.5)
    correlation_id: str | None = None


class BacktestResult(BaseModel):
    """Strategy evaluation report from the Strategy Testing Agent."""

    symbol: str
    timeframe: str
    strategy_name: str
    total_bars: int = Field(ge=0)
    total_trades: int = Field(ge=0)
    win_rate: float = Field(ge=0.0, le=1.0)
    total_return_pct: float
    annualized_sharpe: float
    max_drawdown_pct: float = Field(ge=0.0, le=1.0)
    profit_factor: float = Field(ge=0.0)
    passed_validation: bool
    notes: list[str] = Field(default_factory=list)


class TestedRecommendation(BaseModel):
    """Outbound recommendation produced solely by Research Manager for the Release Gate."""

    recommendation_id: str = Field(default_factory=lambda: str(uuid4()))
    symbol: str
    action: ActionRecommendation
    strategy_name: str
    confidence: float = Field(ge=0.0, le=1.0)
    recommended_position_fraction: float = Field(ge=0.0, le=1.0)
    stop_loss_pct: float | None = Field(default=None, gt=0.0, lt=1.0)
    backtest_passed: bool
    risk_warnings: list[str] = Field(default_factory=list)
    rationale: list[str] = Field(default_factory=list)


class ReleaseGateRecord(BaseModel):
    """Two-stage Release Gate state: Data Quality + Human Approval."""

    release_id: str = Field(default_factory=lambda: str(uuid4()))
    recommendation: TestedRecommendation
    data_quality_passed: bool
    data_quality_reasons: list[str] = Field(default_factory=list)
    human_approval_status: ApprovalStatus
    reviewed_by: str | None = None
    reviewed_at: datetime | None = None
    review_comment: str = Field(default="")
    research_only_fallback: bool = False
    executable_by_lvtrade: bool = False
    created_at: datetime = Field(default_factory=utc_now)


class ReleaseDecisionRequest(BaseModel):
    """Human approval or rejection submitted from the User Portal."""

    decision: str = Field(pattern="^(approve|reject)$")
    reviewer: str = Field(min_length=1)
    comment: str = Field(default="")


class ExecutionFeedbackRecord(BaseModel):
    """Execution outcome returned by external LVTrade to close the feedback loop."""

    feedback_id: str = Field(default_factory=lambda: str(uuid4()))
    recommendation_id: str | None = None
    symbol: str = Field(min_length=1)
    order_status: str = Field(pattern="^(filled|partial|rejected|cancelled)$")
    requested_qty: float = Field(gt=0.0)
    filled_qty: float = Field(ge=0.0)
    expected_price: float = Field(gt=0.0)
    executed_price: float | None = Field(default=None, gt=0.0)
    slippage_bps: float = Field(default=0.0)
    realized_pnl: float = Field(default=0.0)
    reject_reason: str | None = None
    executed_at: datetime = Field(default_factory=utc_now)


class ExecutionFeedbackSummary(BaseModel):
    """Aggregated execution quality metrics stored in Shared Research Core."""

    total_feedbacks: int = Field(ge=0)
    fill_rate: float = Field(ge=0.0, le=1.0)
    avg_slippage_bps: float
    total_realized_pnl: float
    reject_count: int = Field(ge=0)
    recent_records: list[ExecutionFeedbackRecord] = Field(default_factory=list)


class ResearchTaskRequest(BaseModel):
    """Unified task request sent to the Research Manager."""

    symbol: str = Field(min_length=1)
    timeframe: str = Field(default="1h")
    bars: list[OHLCVBar] = Field(min_length=30)
    portfolio_equity: float = Field(default=100_000.0, gt=0.0)
    stop_loss_pct: float = Field(default=0.03, gt=0.0, lt=0.5)
    trades: list[TradeRecord] = Field(default_factory=list)
    news_items: list[NewsItem] = Field(default_factory=list)
    social_posts: list[dict[str, Any]] = Field(default_factory=list)
    use_live_tavily: bool = False
    correlation_id: str | None = None


class TaskCheckpointState(BaseModel):
    """Checkpoint state enabling resumable Research Manager tasks."""

    task_id: str
    correlation_id: str
    symbol: str
    status: str = Field(pattern="^(running|completed|failed)$")
    completed_agents: dict[str, Any] = Field(default_factory=dict)
    pending_agents: list[str] = Field(default_factory=list)
    task_request: ResearchTaskRequest
    last_error: str | None = None
    updated_at: datetime = Field(default_factory=utc_now)


class CombinedResearchSummary(BaseModel):
    """One source of truth summary produced by Research Manager for User Portal."""

    task_id: str
    correlation_id: str
    symbol: str
    timeframe: str
    findings: list[str] = Field(default_factory=list)
    tests: BacktestResult
    risks: list[str] = Field(default_factory=list)
    recommendations: list[TestedRecommendation] = Field(default_factory=list)
    agent_reports: dict[str, Any] = Field(default_factory=dict)
    data_quality: SharedCoreQualityStatus
    release_gate: ReleaseGateRecord
    health_status: AgentHealthStatus
    generated_at: datetime = Field(default_factory=utc_now)
