"""FastAPI application exposing LVTrade-Research insights and event ingestion endpoints."""

from __future__ import annotations

from uuid import uuid4

from fastapi import Depends, FastAPI, Header, HTTPException, status

from src.agents.release_gate import ReleaseGate
from src.agents.research_manager import ResearchManager
from src.analytics.portfolio_optimizer import optimize_portfolio
from src.analytics.risk_sizing import analyze_risk_and_sizing
from src.analytics.sentiment_analyzer import analyze_sentiment
from src.analytics.strategy_tester import run_strategy_backtest
from src.analytics.trade_miner import mine_trade_history
from src.analytics.trend_analyzer import analyze_trend
from src.config import Settings, get_settings
from src.core.shared_core import SharedResearchCore
from src.data_ingestion.tavily_news import TavilyNewsClient, TavilyNotConfiguredError
from src.feedback.ingester import FeedbackIngester
from src.feedback.tracker import PerformanceTracker
from src.feedback.trade_reader import TradeReader
from src.messaging.event_bus import InMemoryEventBus
from src.messaging.serializer import SerializationFormat
from src.monitoring.audit_analyzer import LogAuditAnalyzer
from src.monitoring.health_monitor import HealthMonitor
from src.schemas.contracts import (
    InsightEnvelope,
    LiveSentimentRequest,
    MarketEventAck,
    MarketEventNotification,
    MarketEventSeverity,
    PortfolioAllocationSuggestion,
    PortfolioOptimizationRequest,
    RiskSizingRecommendation,
    RiskSizingRequest,
    SentimentInsight,
    SentimentLabel,
    SentimentRequest,
    StrategyMiningInsight,
    TradeMiningRequest,
    TrendRequest,
    TrendSignal,
)
from src.schemas.multi_agent import (
    ApprovalStatus,
    AuditInsight,
    AuditLogEntry,
    BacktestRequest,
    BacktestResult,
    CombinedResearchSummary,
    ExecutionFeedbackRecord,
    ExecutionFeedbackSummary,
    HealthMonitorSnapshot,
    ReleaseDecisionRequest,
    ReleaseGateRecord,
    ResearchTaskRequest,
)


def create_app(
    settings: Settings | None = None,
    event_bus: InMemoryEventBus | None = None,
    tavily_client: TavilyNewsClient | None = None,
    health_monitor: HealthMonitor | None = None,
) -> FastAPI:
    """Create and configure the LVTrade-Research FastAPI application."""
    cfg = settings or get_settings()
    fmt: SerializationFormat = "msgpack" if cfg.queue_serializer == "msgpack" else "json"
    bus = event_bus or InMemoryEventBus(serializer_format=fmt)
    tavily = tavily_client or TavilyNewsClient(
        api_key=cfg.tavily_api_key,
        base_url=cfg.tavily_base_url,
        timeout_seconds=cfg.tavily_timeout_seconds,
        cache_ttl_seconds=cfg.tavily_cache_ttl_seconds,
    )
    monitor = health_monitor or HealthMonitor()
    audit_analyzer = LogAuditAnalyzer()
    shared_core = SharedResearchCore(
        health_monitor=monitor,
        db_path=None if cfg.database_url else cfg.lvhub_db_path,
        database_url=cfg.database_url,
    )
    release_gate = ReleaseGate(
        event_bus=bus,
        health_monitor=monitor,
        min_sample_size=cfg.min_sample_size,
        max_p_value=cfg.min_significance_p_value,
        audit_analyzer=audit_analyzer,
    )
    research_manager = ResearchManager(
        health_monitor=monitor,
        audit_analyzer=audit_analyzer,
        shared_core=shared_core,
        release_gate=release_gate,
        event_bus=bus,
        tavily_client=tavily,
    )

    application = FastAPI(
        title="LVTrade-Research Insights API",
        version=cfg.app_version,
        description="Decoupled multi-agent research platform with Release Gate, User Portal endpoints, and closed LVTrade execution-feedback loop.",
    )
    application.state.settings = cfg
    application.state.event_bus = bus
    application.state.tavily_client = tavily
    application.state.health_monitor = monitor
    application.state.audit_analyzer = audit_analyzer
    application.state.shared_core = shared_core
    application.state.release_gate = release_gate
    application.state.research_manager = research_manager

    async def verify_api_key(x_api_key: str | None = Header(default=None)) -> None:
        if cfg.app_env == "production" and x_api_key != cfg.bot_shared_api_key:
            raise HTTPException(
                status_code=status.HTTP_401_UNAUTHORIZED,
                detail="Invalid or missing X-API-Key header",
            )

    def _wrap(payload, correlation_id: str | None = None) -> InsightEnvelope:
        return InsightEnvelope(
            correlation_id=correlation_id or str(uuid4()),
            ttl_seconds=cfg.default_signal_ttl_seconds,
            payload=payload,
        )

    @application.get("/health")
    async def health() -> dict[str, object]:
        return {
            "status": "ok",
            "service": cfg.app_name,
            "version": cfg.app_version,
            "env": cfg.app_env,
            "queue_backend": cfg.queue_backend,
        }

    @application.get("/ready")
    async def ready() -> dict[str, object]:
        return {
            "ready": True,
            "published_events": bus.stats.published_count,
            "dlq_depth": bus.stats.dlq_count,
        }

    @application.post(
        "/api/v1/research/trend",
        response_model=InsightEnvelope[TrendSignal],
        dependencies=[Depends(verify_api_key)],
    )
    async def research_trend(request: TrendRequest) -> InsightEnvelope[TrendSignal]:
        signal = analyze_trend(request)
        envelope = _wrap(signal, request.correlation_id)
        await bus.publish(cfg.kafka_topic_signals, envelope)
        return envelope

    @application.post(
        "/api/v1/research/risk-sizing",
        response_model=InsightEnvelope[RiskSizingRecommendation],
        dependencies=[Depends(verify_api_key)],
    )
    async def research_risk_sizing(
        request: RiskSizingRequest,
    ) -> InsightEnvelope[RiskSizingRecommendation]:
        rec = analyze_risk_and_sizing(
            request,
            default_max_fraction=cfg.max_position_fraction,
            kelly_multiplier=cfg.kelly_fraction,
            confidence_level=cfg.confidence_level,
        )
        envelope = _wrap(rec, request.correlation_id)
        if rec.risk_warnings:
            await bus.publish(cfg.kafka_topic_risk_alerts, envelope)
        return envelope

    @application.post(
        "/api/v1/research/sentiment",
        response_model=InsightEnvelope[SentimentInsight],
        dependencies=[Depends(verify_api_key)],
    )
    async def research_sentiment(
        request: SentimentRequest,
    ) -> InsightEnvelope[SentimentInsight]:
        insight = analyze_sentiment(request)
        envelope = _wrap(insight, request.correlation_id)
        await bus.publish(cfg.kafka_topic_signals, envelope)
        return envelope

    @application.post(
        "/api/v1/research/sentiment/live",
        response_model=InsightEnvelope[SentimentInsight],
        dependencies=[Depends(verify_api_key)],
    )
    async def research_live_sentiment(
        request: LiveSentimentRequest,
    ) -> InsightEnvelope[SentimentInsight]:
        try:
            items = await tavily.fetch_news(
                symbol=request.symbol,
                query=request.query,
                topic=request.topic,
                days=request.days,
                max_results=request.max_results,
            )
        except TavilyNotConfiguredError as exc:
            raise HTTPException(
                status_code=status.HTTP_503_SERVICE_UNAVAILABLE,
                detail=str(exc),
            ) from exc

        if not items:
            insight = SentimentInsight(
                symbol=request.symbol.upper(),
                score=0.0,
                label=SentimentLabel.NEUTRAL,
                confidence=0.1,
                item_count=0,
                positive_ratio=0.0,
                negative_ratio=0.0,
                top_drivers=[],
            )
        else:
            insight = analyze_sentiment(
                SentimentRequest(
                    symbol=request.symbol.upper(),
                    items=items,
                    half_life_hours=request.half_life_hours,
                    correlation_id=request.correlation_id,
                )
            )
        envelope = _wrap(insight, request.correlation_id)
        await bus.publish(cfg.kafka_topic_signals, envelope)
        return envelope

    @application.post(
        "/api/v1/research/portfolio/optimize",
        response_model=InsightEnvelope[PortfolioAllocationSuggestion],
        dependencies=[Depends(verify_api_key)],
    )
    async def research_portfolio_optimize(
        request: PortfolioOptimizationRequest,
    ) -> InsightEnvelope[PortfolioAllocationSuggestion]:
        suggestion = optimize_portfolio(request, risk_free_rate=cfg.risk_free_rate)
        envelope = _wrap(suggestion, request.correlation_id)
        await bus.publish(cfg.kafka_topic_signals, envelope)
        return envelope

    @application.post(
        "/api/v1/research/mining/trades",
        response_model=InsightEnvelope[StrategyMiningInsight],
        dependencies=[Depends(verify_api_key)],
    )
    async def research_trade_mining(
        request: TradeMiningRequest,
    ) -> InsightEnvelope[StrategyMiningInsight]:
        insight = mine_trade_history(request)
        return _wrap(insight, request.correlation_id)

    @application.post(
        "/api/v1/research/backtest",
        response_model=InsightEnvelope[BacktestResult],
        dependencies=[Depends(verify_api_key)],
    )
    async def research_backtest(
        request: BacktestRequest,
    ) -> InsightEnvelope[BacktestResult]:
        result = run_strategy_backtest(request)
        envelope = _wrap(result, request.correlation_id)
        await bus.publish(cfg.kafka_topic_signals, envelope)
        return envelope

    @application.post(
        "/api/v1/research/orchestrate",
        response_model=InsightEnvelope[CombinedResearchSummary],
        dependencies=[Depends(verify_api_key)],
    )
    async def research_orchestrate(
        request: ResearchTaskRequest,
    ) -> InsightEnvelope[CombinedResearchSummary]:
        summary = await research_manager.run_research_cycle(request)
        return _wrap(summary, summary.correlation_id)

    @application.post(
        "/api/v1/research/tasks/{task_id}/resume",
        response_model=InsightEnvelope[CombinedResearchSummary],
        dependencies=[Depends(verify_api_key)],
    )
    async def research_resume_task(
        task_id: str,
    ) -> InsightEnvelope[CombinedResearchSummary]:
        try:
            summary = await research_manager.resume_task(task_id)
        except KeyError as exc:
            raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail=str(exc)) from exc
        return _wrap(summary, summary.correlation_id)

    @application.get(
        "/api/v1/portal/status",
        response_model=HealthMonitorSnapshot,
        dependencies=[Depends(verify_api_key)],
    )
    async def portal_status() -> HealthMonitorSnapshot:
        return monitor.snapshot()

    @application.get(
        "/api/v1/portal/audit",
        response_model=AuditInsight,
        dependencies=[Depends(verify_api_key)],
    )
    async def portal_audit() -> AuditInsight:
        return audit_analyzer.analyze()

    @application.get(
        "/api/v1/portal/audit/entries",
        response_model=list[AuditLogEntry],
        dependencies=[Depends(verify_api_key)],
    )
    async def portal_audit_entries(limit: int = 50) -> list[AuditLogEntry]:
        return list(audit_analyzer.recent_entries(limit=max(1, min(limit, 200))))

    @application.get(
        "/api/v1/portal/reports",
        response_model=list[CombinedResearchSummary],
        dependencies=[Depends(verify_api_key)],
    )
    async def portal_reports(limit: int = 20) -> list[CombinedResearchSummary]:
        return research_manager.recent_reports(limit=max(1, min(limit, 50)))

    @application.get(
        "/api/v1/portal/approvals",
        response_model=list[ReleaseGateRecord],
        dependencies=[Depends(verify_api_key)],
    )
    async def portal_list_approvals(
        approval_status: ApprovalStatus | None = None,
    ) -> list[ReleaseGateRecord]:
        return release_gate.list_records(status_filter=approval_status)

    @application.post(
        "/api/v1/portal/approvals/{release_id}",
        response_model=ReleaseGateRecord,
        dependencies=[Depends(verify_api_key)],
    )
    async def portal_review_approval(
        release_id: str,
        decision: ReleaseDecisionRequest,
    ) -> ReleaseGateRecord:
        try:
            return await release_gate.review(release_id, decision)
        except KeyError as exc:
            raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail=str(exc)) from exc
        except ValueError as exc:
            raise HTTPException(status_code=status.HTTP_409_CONFLICT, detail=str(exc)) from exc

    @application.get(
        "/api/v1/lvtrade/recommendations",
        response_model=list[ReleaseGateRecord],
        dependencies=[Depends(verify_api_key)],
    )
    async def lvtrade_approved_recommendations() -> list[ReleaseGateRecord]:
        return release_gate.list_approved_for_lvtrade()

    @application.post(
        "/api/v1/lvtrade/feedback",
        response_model=ExecutionFeedbackSummary,
        dependencies=[Depends(verify_api_key)],
    )
    async def lvtrade_execution_feedback(
        record: ExecutionFeedbackRecord,
    ) -> ExecutionFeedbackSummary:
        return shared_core.record_execution_feedback(record)

    @application.get(
        "/api/v1/lvtrade/feedback",
        response_model=ExecutionFeedbackSummary,
        dependencies=[Depends(verify_api_key)],
    )
    async def lvtrade_feedback_summary(symbol: str | None = None) -> ExecutionFeedbackSummary:
        return shared_core.feedback_summary(symbol=symbol)

    @application.post(
        "/api/v1/events/market",
        response_model=MarketEventAck,
        dependencies=[Depends(verify_api_key)],
    )
    async def ingest_market_event(event: MarketEventNotification) -> MarketEventAck:
        envelope = _wrap(event, event.correlation_id)
        await bus.publish(cfg.kafka_topic_market_events, envelope)
        actions: list[str] = ["log_market_event"]
        if event.severity in (MarketEventSeverity.WARNING, MarketEventSeverity.CRITICAL):
            actions.extend(["refresh_regime_classification", "recompute_risk_limits"])
        return MarketEventAck(
            accepted=True,
            event_id=envelope.event_id,
            topic=cfg.kafka_topic_market_events,
            triggered_actions=actions,
        )

    @application.get("/api/v1/events/stats", dependencies=[Depends(verify_api_key)])
    async def event_stats() -> dict[str, object]:
        return {
            "published_count": bus.stats.published_count,
            "delivered_count": bus.stats.delivered_count,
            "deduplicated_count": bus.stats.deduplicated_count,
            "dlq_count": bus.stats.dlq_count,
            "topics": {k: len(v) for k, v in bus.stats.topic_history.items()},
        }

    @application.get("/api/feedback/recent", dependencies=[Depends(verify_api_key)])
    async def feedback_recent(days: int = 7) -> dict[str, object]:
        reader = TradeReader(cfg.lvtrade_db_path)
        trades = reader.get_recent_trades(days=days)
        stats = reader.get_trade_stats(days=days)
        return {"days": days, "stats": stats, "trades": trades}

    @application.get("/api/feedback/performance", dependencies=[Depends(verify_api_key)])
    async def feedback_performance(days: int = 30) -> dict[str, object]:
        reader = TradeReader(cfg.lvtrade_db_path)
        tracker = PerformanceTracker(shared_core)
        return tracker.get_performance_summary(
            days=days,
            trade_reader=reader,
            output_dir=cfg.feedback_db_path.parent,
        )

    @application.get("/api/feedback/accuracy", dependencies=[Depends(verify_api_key)])
    async def feedback_accuracy(symbol: str = "NIFTY") -> dict[str, object]:
        return PerformanceTracker.get_recommendation_accuracy(
            trends_dir=cfg.processed_data_dir / "trends",
            sentiment_dir=cfg.processed_data_dir / "sentiment",
            market_dir=cfg.raw_data_dir / "market",
            symbol=symbol,
        )

    @application.post("/api/feedback/ingest", dependencies=[Depends(verify_api_key)])
    async def feedback_ingest_manual() -> dict[str, object]:
        ingester = FeedbackIngester(
            shared_core=shared_core,
            lvtrade_db_path=cfg.lvtrade_db_path,
            feedback_db_path=cfg.feedback_db_path,
        )
        return await ingester.ingest_daily_feedback()

    return application


app = create_app()
