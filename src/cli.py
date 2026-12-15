"""Command-line entry point for running LVHub agents, Tavily checks, and daily reports."""

from __future__ import annotations

import argparse
import asyncio
import csv
import json
from collections.abc import Sequence
from datetime import UTC, datetime, timedelta
from pathlib import Path
from typing import Any
from zoneinfo import ZoneInfo

from src.agents.historical.agent import HistoricalDataAgent
from src.agents.leaf_agents import NewsSentimentAgent
from src.agents.market_trend.agent import MarketTrendAgentV2
from src.agents.news_sentiment.agent import NewsSentimentAgentV2
from src.agents.strategy.agent import StrategyTestingAgent, StrategyTestingAgentV2
from src.core.config import Settings, get_settings
from src.core.cost_tracker import ApiCostTracker
from src.core.database import SharedResearchCore
from src.core.logging import configure_logging
from src.core.reporting import (
    generate_daily_report,
    generate_strategy_comparison_report,
    load_lvtrade_fii_dii,
)
from src.core.watchlist import WatchlistManager
from src.data_ingestion.market_loader import generate_synthetic_ohlcv
from src.feedback.ingester import FeedbackIngester
from src.feedback.tracker import PerformanceTracker
from src.gate.release_gate import ReleaseGate, ReleaseGateV2
from src.integrations.openai_client import OpenAISummarizer
from src.integrations.tavily_client import TavilyNewsClient, TavilyNotConfiguredError
from src.manager.manager import ResearchManager, ResearchManagerV2
from src.messaging.event_bus import InMemoryEventBus
from src.monitoring.audit_analyzer import LogAuditAnalyzer
from src.monitoring.health_monitor import HealthMonitor
from src.schemas.multi_agent import ResearchTaskRequest


def _fresh_sample_bars(n_bars: int = 90) -> list:
    """Generate fresh sample OHLCV bars anchored to the current UTC timestamp."""
    bars = generate_synthetic_ohlcv(n_bars=n_bars, drift=0.003, volatility=0.01, seed=42)
    now = datetime.now(UTC)
    offset = now - bars[-1].timestamp
    for bar in bars:
        bar.timestamp = bar.timestamp + offset - timedelta(seconds=30)
    return bars


def _build_runtime(
    cfg: Settings,
    tavily_client: TavilyNewsClient | None = None,
    openai_summarizer: OpenAISummarizer | None = None,
) -> dict[str, Any]:
    monitor = HealthMonitor()
    audit = LogAuditAnalyzer()
    bus = InMemoryEventBus()
    core = SharedResearchCore(
        health_monitor=monitor,
        db_path=None if cfg.database_url else cfg.lvhub_db_path,
        database_url=cfg.database_url,
    )
    tavily = tavily_client or TavilyNewsClient(
        api_key=cfg.tavily_api_key,
        base_url=cfg.tavily_base_url,
        timeout_seconds=cfg.tavily_timeout_seconds,
        cache_ttl_seconds=cfg.tavily_cache_ttl_seconds,
    )
    summarizer = openai_summarizer or OpenAISummarizer(
        api_key=cfg.openai_api_key,
        model=cfg.openai_model,
        timeout_seconds=cfg.openai_timeout_seconds,
    )
    gate = ReleaseGate(
        event_bus=bus,
        health_monitor=monitor,
        min_sample_size=cfg.min_sample_size,
        max_p_value=cfg.min_significance_p_value,
        audit_analyzer=audit,
    )
    manager = ResearchManager(
        health_monitor=monitor,
        audit_analyzer=audit,
        shared_core=core,
        release_gate=gate,
        event_bus=bus,
        tavily_client=tavily,
    )
    historical_agent = HistoricalDataAgent(monitor, audit, core, lvtrade_db_path=cfg.lvtrade_db_path)
    strategy_agent = StrategyTestingAgent(monitor, audit, shared_core=core)
    news_agent = NewsSentimentAgent(
        monitor, audit, tavily_client=tavily, openai_summarizer=summarizer, shared_core=core
    )
    return {
        "monitor": monitor,
        "audit": audit,
        "core": core,
        "tavily": tavily,
        "summarizer": summarizer,
        "gate": gate,
        "manager": manager,
        "historical_agent": historical_agent,
        "strategy_agent": strategy_agent,
        "news_agent": news_agent,
    }


async def run_historical_cmd(cfg: Settings, db_path: str | None = None) -> dict[str, Any]:
    """Run HistoricalDataAgent once against LVTrade's read-only DB (or sample bars)."""
    rt = _build_runtime(cfg)
    core: SharedResearchCore = rt["core"]
    await core.initialize_db()
    agent: HistoricalDataAgent = rt["historical_agent"]
    target_db = Path(db_path) if db_path else cfg.lvtrade_db_path
    if target_db.is_file():
        return await agent.ingest_lvtrade_history(db_path=target_db)
    task = ResearchTaskRequest(symbol="NIFTY50", timeframe="1h", bars=_fresh_sample_bars(60))
    return await agent.run(task, "cli-historical")


async def run_strategy_cmd(
    cfg: Settings,
    symbol: str = "NIFTY50",
    report_dir: str | Path | None = None,
) -> dict[str, Any]:
    """Run StrategyTestingAgent 60/40 walk-forward comparison and generate MD/CSV reports."""
    rt = _build_runtime(cfg)
    core: SharedResearchCore = rt["core"]
    await core.initialize_db()
    agent: StrategyTestingAgent = rt["strategy_agent"]
    comparison = await agent.compare_all_strategies(
        symbol=symbol,
        timeframe="1h",
        bars=_fresh_sample_bars(120),
    )
    out_dir = Path(report_dir) if report_dir else cfg.processed_data_dir / "reports"
    md_path, csv_path = generate_strategy_comparison_report(
        symbol=symbol, comparison=comparison, output_dir=out_dir
    )
    return {
        "symbol": comparison["symbol"],
        "strategies_tested": comparison["strategies_tested"],
        "best_strategy": comparison["best_strategy"],
        "rankings": [{k: v for k, v in r.items() if k != "equity_curve"} for r in comparison["rankings"]],
        "comparison_md": str(md_path),
        "comparison_csv": str(csv_path),
    }


async def run_tavily_cmd(
    cfg: Settings,
    query: str = "NIFTY 50 market trend today",
    symbol: str = "NIFTY50",
    tavily_client: TavilyNewsClient | None = None,
) -> dict[str, Any]:
    """Run Tavily search, save raw JSON to data/raw/, and return top 3 results."""
    rt = _build_runtime(cfg, tavily_client=tavily_client)
    tavily: TavilyNewsClient = rt["tavily"]
    items, raw_path = await tavily.search_and_save_raw(
        query=query,
        symbol=symbol,
        raw_dir=cfg.raw_data_dir,
        max_results=3,
    )
    return {
        "query": query,
        "raw_file": str(raw_path),
        "results": [
            {"title": item.title, "source": item.source, "summary": item.body[:240]} for item in items[:3]
        ],
    }


async def run_all_cmd(
    cfg: Settings,
    symbol: str = "NIFTY50",
    report_dir: str | Path | None = None,
    tavily_client: TavilyNewsClient | None = None,
    openai_summarizer: OpenAISummarizer | None = None,
    interactive_approve: bool = False,
) -> dict[str, Any]:
    """Run full pipeline (Historical -> News/Sentiment -> Strategy -> Release Gate) with cost tracking."""
    rt = _build_runtime(cfg, tavily_client=tavily_client, openai_summarizer=openai_summarizer)
    core: SharedResearchCore = rt["core"]
    await core.initialize_db()
    cost_tracker = ApiCostTracker(csv_path=cfg.processed_data_dir / "api_costs.csv")
    errors: list[str] = []

    # 1. Historical Data Agent
    hist_stats: dict[str, Any] = {}
    try:
        if cfg.lvtrade_db_path.is_file():
            hist_stats = await rt["historical_agent"].ingest_lvtrade_history(cfg.lvtrade_db_path)
    except Exception as exc:
        errors.append(f"historical: {exc}")

    # 2. News & Sentiment Agent (daily cache + OpenAI top-5 + DB)
    news_bundle: dict[str, Any] = {"overall_score": 0.0, "overall_label": "NEUTRAL", "articles": []}
    try:
        news_bundle = await rt["news_agent"].run_daily_news_pipeline(
            watchlist=[symbol] if symbol != "NIFTY50" else None,
            cache_dir=cfg.raw_data_dir / "news",
            cost_tracker=cost_tracker,
        )
    except TavilyNotConfiguredError:
        pass
    except Exception as exc:
        errors.append(f"news_sentiment: {exc}")

    # 3. Strategy Testing Agent
    bars = _fresh_sample_bars(120)
    out_dir = Path(report_dir) if report_dir else cfg.processed_data_dir / "reports"
    strategy_comp: dict[str, Any] = {"best_strategy": None, "rankings": []}
    comp_md_path: Path | None = None
    comp_csv_path: Path | None = None
    try:
        strategy_comp = await rt["strategy_agent"].compare_all_strategies(
            symbol=symbol, timeframe="1h", bars=bars
        )
        comp_md_path, comp_csv_path = generate_strategy_comparison_report(
            symbol=symbol, comparison=strategy_comp, output_dir=out_dir
        )
    except Exception as exc:
        errors.append(f"strategy: {exc}")

    # 4. Research Manager + Release Gate (inject BEARISH sentiment warning if applicable)
    summary = await rt["manager"].run_research_cycle(
        ResearchTaskRequest(symbol=symbol, timeframe="1h", bars=bars)
    )
    gate_record = summary.release_gate
    if news_bundle.get("overall_label") == "BEARISH":
        gate_record.recommendation.risk_warnings.append(
            f"Market Context BEARISH (score={news_bundle.get('overall_score', 0.0):+.2f}); review before execution."
        )
    if interactive_approve and gate_record.data_quality_passed:
        gate_record = await rt["gate"].prompt_cli_approval(gate_record.release_id)

    fii_dii = load_lvtrade_fii_dii()
    market_context = {
        "overall_label": news_bundle.get("overall_label", "NEUTRAL"),
        "overall_score": news_bundle.get("overall_score", 0.0),
        "sector_outlook": f"Sentiment {news_bundle.get('overall_label', 'NEUTRAL')} across {len(news_bundle.get('articles', []))} analyzed headlines.",
        "articles": news_bundle.get("articles", []),
        "fii_dii": fii_dii,
    }
    tavily_items = [
        {"title": a.get("headline"), "source": a.get("source", "tavily"), "body": a.get("summary", "")}
        for a in news_bundle.get("articles", [])
    ]

    # 5. Passive Execution Feedback Loop
    feedback_bundle: dict[str, Any] | None = None
    try:
        ingester = FeedbackIngester(core, lvtrade_db_path=cfg.lvtrade_db_path)
        tracker = PerformanceTracker(core)
        rec_seed = [
            {
                "recommendation_id": gate_record.recommendation.recommendation_id,
                "symbol": symbol,
                "strategy_name": strategy_comp.get("best_strategy")
                or gate_record.recommendation.strategy_name,
                "recommended_entry": float(bars[-1].close),
                "recommended_at": gate_record.created_at.isoformat(),
            }
        ]
        reconciled = await ingester.ingest(rec_seed)
        all_fb = await core.list_recommendation_feedback(limit=200) if core.has_persistence else reconciled
        fb_metrics = tracker.compute_metrics(all_fb, total_recommendations=max(len(all_fb), 1))
        strat_confs = await tracker.update_strategy_confidences(all_fb)
        rt["strategy_agent"].apply_feedback_confidences(strategy_comp, strat_confs)
        feedback_bundle = {"metrics": fb_metrics, "strategy_confidences": strat_confs}
    except Exception as exc:
        errors.append(f"feedback: {exc}")

    report_path = generate_daily_report(
        symbol=symbol,
        output_dir=out_dir,
        tavily_news=tavily_items,
        historical_stats=hist_stats or None,
        strategy_comparison=strategy_comp,
        release_gate_records=[gate_record.model_dump(mode="json")],
        market_context=market_context,
        execution_feedback=feedback_bundle,
    )
    cost_csv = cost_tracker.flush_daily()
    return {
        "task_id": summary.task_id,
        "symbol": symbol,
        "best_strategy": strategy_comp["best_strategy"],
        "sentiment_label": news_bundle.get("overall_label", "NEUTRAL"),
        "sentiment_score": news_bundle.get("overall_score", 0.0),
        "gate_status": gate_record.human_approval_status.value,
        "news_cache_file": news_bundle.get("cache_file"),
        "comparison_md": str(comp_md_path) if comp_md_path else None,
        "comparison_csv": str(comp_csv_path) if comp_csv_path else None,
        "report_path": str(report_path),
        "api_costs_csv": str(cost_csv),
        "api_costs": cost_tracker.summary(),
        "errors": errors,
    }


def status_cmd(cfg: Settings) -> dict[str, Any]:
    """Return health status of all LVHub agents."""
    rt = _build_runtime(cfg)
    manager: ResearchManager = rt["manager"]
    agents = [
        manager.historical_data_agent.get_status(),
        manager.strategy_testing_agent.get_status(),
        manager.market_trend_agent.get_status(),
        manager.news_sentiment_agent.get_status(),
        manager.risk_agent.get_status(),
        manager.trade_analysis_agent.get_status(),
    ]
    return {
        "overall_status": rt["monitor"].snapshot().overall_status.value,
        "persistence": "postgresql" if rt["core"].uses_postgres else "sqlite",
        "agents": agents,
    }


def dashboard_cmd(cfg: Settings) -> dict[str, Any]:
    """Return health dashboard metrics: last run, agents, today's API usage, DB sizes, next run."""
    ist = ZoneInfo("Asia/Kolkata")
    now_ist = datetime.now(ist)
    today_str = now_ist.strftime("%Y-%m-%d")

    state_path = cfg.processed_data_dir / "scheduler_state.json"
    last_run: dict[str, Any] = {"last_run_at": None, "status": "never", "duration_seconds": 0.0}
    if state_path.is_file():
        try:
            loaded = json.loads(state_path.read_text(encoding="utf-8"))
            last_run = {
                "last_run_at": loaded.get("last_run_at"),
                "status": loaded.get("status", "unknown"),
                "duration_seconds": loaded.get("duration_seconds", 0.0),
            }
        except Exception:
            pass

    costs_path = cfg.processed_data_dir / "api_costs.csv"
    api_usage_today = {"tavily_calls": 0, "openai_tokens": 0, "estimated_cost": 0.0}
    if costs_path.is_file():
        with costs_path.open("r", encoding="utf-8", newline="") as fh:
            for row in csv.DictReader(fh):
                if row.get("date") == today_str:
                    api_usage_today["tavily_calls"] += int(float(row.get("tavily_calls") or 0))
                    api_usage_today["openai_tokens"] += int(float(row.get("openai_tokens") or 0))
                    api_usage_today["estimated_cost"] = round(
                        api_usage_today["estimated_cost"] + float(row.get("estimated_cost") or 0.0),
                        6,
                    )

    db_sizes = {
        "lvhub_sqlite_bytes": cfg.lvhub_db_path.stat().st_size if cfg.lvhub_db_path.is_file() else 0,
        "lvtrade_sqlite_bytes": cfg.lvtrade_db_path.stat().st_size if cfg.lvtrade_db_path.is_file() else 0,
        "postgres_configured": bool(cfg.database_url),
    }

    target = now_ist.replace(hour=16, minute=0, second=0, microsecond=0)
    if target <= now_ist:
        target = target + timedelta(days=1)
    while target.weekday() >= 5:
        target = target + timedelta(days=1)

    stat_snapshot = status_cmd(cfg)
    return {
        "last_run": last_run,
        "agents": stat_snapshot["agents"],
        "api_usage_today": api_usage_today,
        "database_sizes": db_sizes,
        "next_scheduled_run_ist": target.isoformat(),
    }


def trend_cmd(
    cfg: Settings,
    symbol: str = "NIFTY",
    run_all: bool = False,
) -> dict[str, Any]:
    """Run Market Trend Agent v2 on real stored market data."""
    agent = MarketTrendAgentV2(
        raw_market_dir=cfg.raw_data_dir / "market",
        processed_trends_dir=cfg.processed_data_dir / "trends",
    )
    if run_all:
        return agent.run_all(symbols=cfg.market_symbols)
    return agent.run_for_symbol(symbol=symbol).to_dict()


async def sentiment_cmd(
    cfg: Settings,
    verbose: bool = False,
) -> dict[str, Any]:
    """Run News & Sentiment Agent v2 on real/cached news and return SentimentReport."""
    rt = _build_runtime(cfg)
    agent = NewsSentimentAgentV2(
        tavily_client=rt["tavily"],
        openai_summarizer=rt["summarizer"],
        raw_news_dir=cfg.raw_data_dir / "news",
        processed_sentiment_dir=cfg.processed_data_dir / "sentiment",
    )
    result = await agent.run()
    if not verbose:
        result = {k: v for k, v in result.items() if k != "articles"}
    return result


async def run_v2_cmd(cfg: Settings, symbol: str = "NIFTY") -> dict[str, Any]:
    """Run full ResearchManagerV2 daily research pipeline now."""
    manager = ResearchManagerV2(settings=cfg)
    res = await manager.run_daily_research(symbol=symbol)
    return {
        "brief": res["brief"].to_dict(),
        "gate_result": res["gate_result"],
        "timings_ms": res["timings_ms"],
        "brief_path": res["brief_path"],
    }


def brief_cmd(cfg: Settings) -> dict[str, Any]:
    """Return the latest DailyBrief JSON from data/processed/briefs/latest.json."""
    latest_path = cfg.processed_data_dir / "briefs" / "latest.json"
    if not latest_path.is_file():
        return {"status": "no_brief_found", "path": str(latest_path)}
    return json.loads(latest_path.read_text(encoding="utf-8"))


def gate_cmd(
    cfg: Settings, action: str = "status", brief_id: str | None = None, reason: str = ""
) -> dict[str, Any]:
    """Inspect or act on ReleaseGateV2 status."""
    gate = ReleaseGateV2(
        raw_market_dir=cfg.data_dir / "raw" / "market",
        gate_state_dir=cfg.processed_data_dir / "gate",
    )
    if action == "status":
        return gate.latest_status() or {"status": "no_gate_records"}
    if action == "approve" and brief_id:
        return gate.approve(brief_id)
    if action == "reject" and brief_id:
        return gate.reject(brief_id, reason=reason or "rejected via CLI")
    return {"error": f"Invalid gate action: {action}"}


def backtest_cmd(
    cfg: Settings,
    strategy: str = "ema_crossover",
    symbol: str = "NIFTY",
    compare_all: bool = False,
) -> dict[str, Any]:
    """Run real-data backtest for a single strategy or compare all strategies."""
    agent = StrategyTestingAgentV2(
        raw_market_dir=cfg.raw_data_dir / "market",
        processed_backtests_dir=cfg.processed_data_dir / "backtests",
    )
    if compare_all:
        return agent.run_weekly_comparison(symbol=symbol)
    return agent.run_single(strategy=strategy, symbol=symbol)


def watchlist_cmd(
    action: str | None = None,
    symbol: str | None = None,
    token: str = "",
    sector: str = "GENERAL",
    reason: str = "",
    yaml_path: str | Path = Path("config/watchlist.yaml"),
) -> dict[str, Any]:
    """List, add, or remove symbols in config/watchlist.yaml."""
    mgr = WatchlistManager(yaml_path=yaml_path)
    if action == "add" and symbol:
        item = mgr.add_to_watchlist(symbol=symbol, token=token, sector=sector, reason=reason)
        return {"action": "added", "item": item.to_dict()}
    if action == "remove" and symbol:
        removed = mgr.remove_from_watchlist(symbol=symbol)
        return {"action": "removed", "symbol": symbol.upper(), "removed": removed}
    items = [it.to_dict() for it in mgr.get_watchlist()]
    return {"count": len(items), "watchlist": items}


def build_parser() -> argparse.ArgumentParser:
    """Build CLI argument parser for python -m src.cli."""
    parser = argparse.ArgumentParser(prog="lvhub", description="LVHub Research CLI Runner")
    sub = parser.add_subparsers(dest="command", required=True)

    p_hist = sub.add_parser("run-historical", help="Run Historical Data Agent once")
    p_hist.add_argument("--db-path", default=None, help="Optional override path to LVTrade SQLite DB")

    p_strat = sub.add_parser("run-strategy", help="Run Strategy Testing Agent once")
    p_strat.add_argument("--symbol", default="NIFTY50", help="Symbol to backtest")

    p_tav = sub.add_parser("run-tavily", help="Run Tavily search and save raw results")
    p_tav.add_argument("--query", default="NIFTY 50 market trend today", help="Search query")
    p_tav.add_argument("--symbol", default="NIFTY50", help="Symbol tag")

    p_all = sub.add_parser("run-all", help="Run full research cycle and generate daily report")
    p_all.add_argument("--symbol", default="NIFTY50", help="Primary symbol")
    p_all.add_argument("--approve", action="store_true", help="Prompt for Gate 2 CLI human approval")

    sub.add_parser("status", help="Show agent health status")
    sub.add_parser("dashboard", help="Show health dashboard, API usage, DB sizes, and next run")

    p_trend = sub.add_parser("trend", help="Run Market Trend Agent v2 on real market data")
    p_trend.add_argument("--symbol", default="NIFTY", help="Index/stock symbol (default: NIFTY)")
    p_trend.add_argument(
        "--all", action="store_true", dest="run_all", help="Analyze all symbols and sector rotation"
    )

    p_sent = sub.add_parser("sentiment", help="Run News & Sentiment Agent v2")
    p_sent.add_argument("--verbose", action="store_true", help="Include all scored articles in output")

    p_run = sub.add_parser("run", help="Run full ResearchManagerV2 daily research pipeline now")
    p_run.add_argument("--symbol", default="NIFTY", help="Primary symbol (default: NIFTY)")

    sub.add_parser("brief", help="Show latest DailyBrief")

    p_gate = sub.add_parser("gate", help="Release Gate v2 commands")
    p_gate.add_argument("gate_action", choices=["status", "approve", "reject"], help="Gate action")
    p_gate.add_argument("--brief-id", default=None, help="Brief ID for approve/reject")
    p_gate.add_argument("--reason", default="", help="Rejection reason")

    p_bt = sub.add_parser("backtest", help="Run Strategy Testing Agent v2 real-data backtest")
    p_bt.add_argument("--strategy", default="ema_crossover", help="Strategy name")
    p_bt.add_argument("--symbol", default="NIFTY", help="Symbol to backtest")
    p_bt.add_argument("--all", action="store_true", dest="compare_all", help="Compare all strategies")

    p_wl = sub.add_parser("watchlist", help="Manage LVHub stock watchlist")
    p_wl.add_argument("wl_action", nargs="?", choices=["add", "remove"], default=None)
    p_wl.add_argument("wl_symbol", nargs="?", default=None)
    p_wl.add_argument("--token", default="", help="Angel One token")
    p_wl.add_argument("--sector", default="GENERAL", help="Sector name")
    p_wl.add_argument("--reason", default="", help="Reason for adding")
    return parser


def main(argv: Sequence[str] | None = None, settings: Settings | None = None) -> int:
    """CLI entry point."""
    cfg = settings or get_settings()
    configure_logging(level=cfg.log_level)
    parser = build_parser()
    args = parser.parse_args(list(argv) if argv is not None else None)

    if args.command == "run-historical":
        output = asyncio.run(run_historical_cmd(cfg, db_path=args.db_path))
    elif args.command == "run-strategy":
        output = asyncio.run(run_strategy_cmd(cfg, symbol=args.symbol))
    elif args.command == "run-tavily":
        output = asyncio.run(run_tavily_cmd(cfg, query=args.query, symbol=args.symbol))
    elif args.command == "run-all":
        output = asyncio.run(run_all_cmd(cfg, symbol=args.symbol, interactive_approve=args.approve))
    elif args.command == "status":
        output = status_cmd(cfg)
    elif args.command == "dashboard":
        output = dashboard_cmd(cfg)
    elif args.command == "trend":
        output = trend_cmd(cfg, symbol=args.symbol, run_all=args.run_all)
    elif args.command == "sentiment":
        output = asyncio.run(sentiment_cmd(cfg, verbose=args.verbose))
    elif args.command == "run":
        output = asyncio.run(run_v2_cmd(cfg, symbol=args.symbol))
    elif args.command == "brief":
        output = brief_cmd(cfg)
    elif args.command == "gate":
        output = gate_cmd(cfg, action=args.gate_action, brief_id=args.brief_id, reason=args.reason)
    elif args.command == "backtest":
        output = backtest_cmd(
            cfg,
            strategy=args.strategy,
            symbol=args.symbol,
            compare_all=args.compare_all,
        )
    elif args.command == "watchlist":
        output = watchlist_cmd(
            action=args.wl_action,
            symbol=args.wl_symbol,
            token=args.token,
            sector=args.sector,
            reason=args.reason,
        )
    else:
        parser.print_help()
        return 1

    print(json.dumps(output, indent=2, default=str))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
