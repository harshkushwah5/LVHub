"""FastAPI application exposing LVTrade-Research insights and event ingestion endpoints."""

from __future__ import annotations

import csv
import io
import json
from pathlib import Path
from uuid import uuid4

from fastapi import Depends, FastAPI, Header, HTTPException, Query, status
from fastapi.middleware.cors import CORSMiddleware
from fastapi.responses import HTMLResponse, Response
from fastapi.staticfiles import StaticFiles

from src.agents.market_trend.watchlist_analyzer import analyze_watchlist
from src.agents.release_gate import ReleaseGate
from src.agents.research_manager import ResearchManager
from src.agents.strategy.agent import StrategyTestingAgentV2
from src.analytics.portfolio_optimizer import optimize_portfolio
from src.analytics.risk_sizing import analyze_risk_and_sizing
from src.analytics.sentiment_analyzer import analyze_sentiment
from src.analytics.strategy_tester import run_strategy_backtest
from src.analytics.trade_miner import mine_trade_history
from src.analytics.trend_analyzer import analyze_trend
from src.config import Settings, get_settings
from src.core.circuit_breaker import get_circuit_registry
from src.core.shared_core import SharedResearchCore
from src.core.watchlist import WatchlistManager
from src.data_ingestion.tavily_news import TavilyNewsClient, TavilyNotConfiguredError
from src.feedback.ingester import FeedbackIngester
from src.feedback.portfolio import PortfolioAnalyzer
from src.feedback.tracker import PerformanceTracker
from src.feedback.trade_reader import TradeReader
from src.gate.release_gate import ReleaseGateV2
from src.manager.manager import ResearchManagerV2
from src.messaging.event_bus import InMemoryEventBus
from src.messaging.serializer import SerializationFormat
from src.monitoring.audit_analyzer import LogAuditAnalyzer
from src.monitoring.cost_tracker import MonitoringCostTracker
from src.monitoring.health import get_system_health
from src.monitoring.health_monitor import HealthMonitor
from src.monitoring.metrics import MetricsCollector
from src.monitoring.uptime import UptimeMonitor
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
        description="Decoupled multi-agent research platform with Release Gate, Dashboard, and closed LVTrade execution-feedback loop.",
    )
    application.add_middleware(
        CORSMiddleware,
        allow_origins=["*"],
        allow_credentials=True,
        allow_methods=["*"],
        allow_headers=["*"],
    )
    static_dir = Path(__file__).resolve().parent / "static"
    templates_dir = Path(__file__).resolve().parent / "templates"
    if static_dir.is_dir():
        application.mount("/static", StaticFiles(directory=str(static_dir)), name="static")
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

    def _load_json_history(folder: Path, days: int) -> list[dict[str, object]]:
        if not folder.is_dir():
            return []
        files = sorted(
            [p for p in folder.glob("*.json") if p.name != "latest.json"],
            reverse=True,
        )[: max(1, days)]
        items: list[dict[str, object]] = []
        for f in files:
            try:
                items.append(json.loads(f.read_text(encoding="utf-8")))
            except Exception:
                continue
        return items

    @application.get("/", response_class=HTMLResponse)
    async def dashboard_home() -> HTMLResponse:
        html_path = templates_dir / "dashboard.html"
        if not html_path.is_file():
            return HTMLResponse("<h1>LVHub Dashboard</h1>", status_code=200)
        return HTMLResponse(html_path.read_text(encoding="utf-8"), status_code=200)

    @application.get("/api/health")
    async def api_health() -> dict[str, object]:
        snap = monitor.snapshot()
        state_file = cfg.processed_data_dir / "scheduler_state.json"
        last_run_at = None
        if state_file.is_file():
            try:
                last_run_at = json.loads(state_file.read_text(encoding="utf-8")).get("last_run_at")
            except Exception:
                last_run_at = None
        return {
            "status": snap.overall_status.value,
            "last_run_at": last_run_at,
            "agents": [c.model_dump(mode="json") for c in snap.components],
        }

    @application.get("/api/health/circuits")
    async def api_health_circuits() -> dict[str, object]:
        return {"circuits": get_circuit_registry().all_statuses()}

    @application.get("/api/costs")
    async def api_costs() -> dict[str, object]:
        tracker = MonitoringCostTracker(store_path=cfg.data_dir / "metrics" / "api_costs.json")
        return tracker.summary()

    @application.get("/api/monitoring/summary")
    async def api_monitoring_summary() -> dict[str, object]:
        metrics = MetricsCollector(db_path=cfg.data_dir / "metrics" / "metrics.db")
        uptime = UptimeMonitor(log_path=cfg.data_dir / "metrics" / "uptime.log")
        tracker = MonitoringCostTracker(store_path=cfg.data_dir / "metrics" / "api_costs.json")
        return {
            "health": get_system_health(settings=cfg, metrics=metrics),
            "circuits": get_circuit_registry().all_statuses(),
            "api_calls_24h": metrics.get_api_counts_24h(),
            "error_rate_7d": metrics.get_error_rate_7d(),
            "uptime_30d_pct": uptime.uptime_percentage_30d(),
            "costs": tracker.summary(),
        }

    @application.get("/api/backtest/latest")
    async def api_backtest_latest() -> dict[str, object]:
        latest_path = cfg.processed_data_dir / "backtests" / "latest.json"
        if latest_path.is_file():
            return json.loads(latest_path.read_text(encoding="utf-8"))
        history = _load_json_history(cfg.processed_data_dir / "backtests", days=1)
        return history[0] if history else {"status": "empty"}

    @application.get("/api/backtest/history")
    async def api_backtest_history(days: int = Query(default=30, ge=1, le=365)) -> dict[str, object]:
        items = _load_json_history(cfg.processed_data_dir / "backtests", days=days)
        return {"days": days, "history": items}

    @application.post("/api/backtest/run", dependencies=[Depends(verify_api_key)])
    async def api_backtest_run(symbol: str = "NIFTY", strategy: str | None = None) -> dict[str, object]:
        agent = StrategyTestingAgentV2(
            raw_market_dir=cfg.data_dir / "raw" / "market",
            processed_backtests_dir=cfg.processed_data_dir / "backtests",
        )
        if strategy:
            return agent.run_single(strategy=strategy, symbol=symbol)
        return agent.run_weekly_comparison(symbol=symbol)

    @application.get("/api/watchlist")
    async def api_watchlist() -> dict[str, object]:
        watchlist_path = Path("config/watchlist.yaml")
        manager = WatchlistManager(yaml_path=watchlist_path)
        items = [item.to_dict() for item in manager.get_watchlist()]
        latest_path = cfg.processed_data_dir / "watchlist" / "latest.json"
        latest_report = json.loads(latest_path.read_text(encoding="utf-8")) if latest_path.is_file() else None
        return {
            "count": len(items),
            "items": items,
            "latest_analysis": latest_report,
        }

    @application.post("/api/watchlist/add", dependencies=[Depends(verify_api_key)])
    async def api_watchlist_add(payload: dict[str, object]) -> dict[str, object]:
        symbol = str(payload.get("symbol") or "").strip().upper()
        if not symbol:
            raise HTTPException(status_code=400, detail="symbol is required")
        token = str(payload.get("token") or "")
        sector = str(payload.get("sector") or "GENERAL")
        reason = str(payload.get("reason") or "")
        manager = WatchlistManager(yaml_path=Path("config/watchlist.yaml"))
        item = manager.add_to_watchlist(symbol=symbol, token=token, sector=sector, reason=reason)
        return {"status": "added", "item": item.to_dict()}

    @application.delete("/api/watchlist/{symbol}", dependencies=[Depends(verify_api_key)])
    async def api_watchlist_remove(symbol: str) -> dict[str, object]:
        manager = WatchlistManager(yaml_path=Path("config/watchlist.yaml"))
        removed = manager.remove_from_watchlist(symbol)
        if not removed:
            raise HTTPException(status_code=404, detail=f"Symbol '{symbol.upper()}' not found in watchlist")
        return {"status": "removed", "symbol": symbol.upper()}

    @application.get("/api/watchlist/report")
    async def api_watchlist_report(run: bool = False) -> dict[str, object]:
        processed_dir = cfg.processed_data_dir / "watchlist"
        latest_path = processed_dir / "latest.json"
        if run or not latest_path.is_file():
            return analyze_watchlist(
                watchlist_path=Path("config/watchlist.yaml"),
                raw_market_dir=cfg.data_dir / "raw" / "market",
                processed_watchlist_dir=processed_dir,
            )
        return json.loads(latest_path.read_text(encoding="utf-8"))

    @application.get("/api/portfolio")
    async def api_portfolio() -> dict[str, object]:
        analyzer = PortfolioAnalyzer(
            lvtrade_db_path=cfg.lvtrade_db_path,
            watchlist_path=Path("config/watchlist.yaml"),
            raw_market_dir=cfg.data_dir / "raw" / "market",
            processed_trends_dir=cfg.processed_data_dir / "trends",
        )
        return analyzer.get_portfolio_summary()

    @application.get("/api/status")
    async def api_status() -> dict[str, object]:
        snap = monitor.snapshot()
        gate_v2 = ReleaseGateV2(
            raw_market_dir=cfg.data_dir / "raw" / "market",
            gate_state_dir=cfg.processed_data_dir / "gate",
        )
        return {
            "overall_status": snap.overall_status.value,
            "agents": [c.model_dump(mode="json") for c in snap.components],
            "data_freshness": [d.model_dump(mode="json") for d in snap.data_freshness],
            "gate_status": gate_v2.latest_status(),
        }

    @application.get("/api/trend/latest")
    async def api_trend_latest(symbol: str = "NIFTY") -> dict[str, object]:
        history = _load_json_history(cfg.processed_data_dir / "trends", days=1)
        if not history:
            return {"status": "empty", "symbol": symbol.upper()}
        latest = history[0]
        reports = latest.get("reports")
        if isinstance(reports, dict) and symbol.upper() in reports:
            return {"date": latest.get("date"), "report": reports[symbol.upper()]}
        return latest

    @application.get("/api/trend/history")
    async def api_trend_history(
        days: int = Query(default=7, ge=1, le=365), symbol: str = "NIFTY"
    ) -> dict[str, object]:
        raw_items = _load_json_history(cfg.processed_data_dir / "trends", days=days)
        flattened: list[dict[str, object]] = []
        for item in reversed(raw_items):
            reports = item.get("reports")
            if isinstance(reports, dict) and symbol.upper() in reports:
                flattened.append(reports[symbol.upper()])
            else:
                flattened.append(item)
        return {"days": days, "symbol": symbol.upper(), "history": flattened}

    @application.get("/api/sentiment/latest")
    async def api_sentiment_latest() -> dict[str, object]:
        history = _load_json_history(cfg.processed_data_dir / "sentiment", days=1)
        if not history:
            return {"status": "empty"}
        return history[0]

    @application.get("/api/sentiment/history")
    async def api_sentiment_history(days: int = Query(default=7, ge=1, le=365)) -> dict[str, object]:
        raw_items = _load_json_history(cfg.processed_data_dir / "sentiment", days=days)
        reports = [item.get("report", item) for item in reversed(raw_items)]
        return {"days": days, "history": reports}

    @application.get("/api/brief/latest")
    async def api_brief_latest() -> dict[str, object]:
        latest_path = cfg.processed_data_dir / "briefs" / "latest.json"
        if latest_path.is_file():
            return json.loads(latest_path.read_text(encoding="utf-8"))
        history = _load_json_history(cfg.processed_data_dir / "briefs", days=1)
        return history[0] if history else {"status": "empty"}

    @application.get("/api/brief/history")
    async def api_brief_history(days: int = Query(default=7, ge=1, le=365)) -> dict[str, object]:
        items = _load_json_history(cfg.processed_data_dir / "briefs", days=days)
        return {"days": days, "history": items}

    @application.post("/api/brief/run", dependencies=[Depends(verify_api_key)])
    async def api_brief_run(symbol: str = "NIFTY") -> dict[str, object]:
        manager_v2 = ResearchManagerV2(settings=cfg)
        res = await manager_v2.run_daily_research(symbol=symbol)
        return {
            "brief": res["brief"].to_dict(),
            "gate_result": res["gate_result"],
            "timings_ms": res["timings_ms"],
            "brief_path": res["brief_path"],
        }

    @application.get("/api/gate/status")
    async def api_gate_status() -> dict[str, object]:
        gate_v2 = ReleaseGateV2(
            raw_market_dir=cfg.data_dir / "raw" / "market",
            gate_state_dir=cfg.processed_data_dir / "gate",
        )
        return gate_v2.latest_status() or {"status": "empty"}

    @application.post("/api/gate/approve", dependencies=[Depends(verify_api_key)])
    async def api_gate_approve(brief_id: str | None = None, reviewer: str = "portal") -> dict[str, object]:
        gate_v2 = ReleaseGateV2(
            raw_market_dir=cfg.data_dir / "raw" / "market",
            gate_state_dir=cfg.processed_data_dir / "gate",
        )
        target_id = brief_id
        if not target_id:
            latest = gate_v2.latest_status()
            if not latest or "brief_id" not in latest:
                raise HTTPException(status_code=404, detail="No ReleaseGateV2 record found")
            target_id = str(latest["brief_id"])
        try:
            return gate_v2.approve(target_id, reviewer=reviewer)
        except KeyError as exc:
            raise HTTPException(status_code=404, detail=str(exc)) from exc
        except ValueError as exc:
            raise HTTPException(status_code=409, detail=str(exc)) from exc

    @application.get("/api/export/csv")
    async def api_export_csv(
        type: str = Query(default="trend", pattern="^(trend|sentiment|feedback)$"),
        days: int = Query(default=30, ge=1, le=365),
        symbol: str = "NIFTY",
    ) -> Response:
        buf = io.StringIO()
        if type == "trend":
            rows = (await api_trend_history(days=days, symbol=symbol))["history"]
            fieldnames = [
                "date",
                "symbol",
                "trend",
                "confidence",
                "ema20",
                "ema50",
                "rsi14",
                "atr14",
                "adx14",
                "macd_histogram",
            ]
        elif type == "sentiment":
            rows = (await api_sentiment_history(days=days))["history"]
            fieldnames = ["date", "overall_sentiment", "overall_score", "article_count", "vs_yesterday"]
        else:
            reader = TradeReader(cfg.lvtrade_db_path)
            rows = reader.get_recent_trades(days=days)
            fieldnames = [
                "id",
                "symbol",
                "side",
                "strategy_name",
                "qty",
                "entry_price",
                "exit_price",
                "gross_pnl",
                "charges",
                "net_pnl",
                "status",
            ]

        writer = csv.DictWriter(buf, fieldnames=fieldnames, extrasaction="ignore")
        writer.writeheader()
        for r in rows:
            if isinstance(r, dict):
                writer.writerow(r)

        return Response(
            content=buf.getvalue(),
            media_type="text/csv",
            headers={"Content-Disposition": f'attachment; filename="lvhub_{type}_{days}d.csv"'},
        )

    return application


app = create_app()
