"""Error scenario & resilience tests for LVHub v0.3.0."""

from __future__ import annotations

import asyncio
import sqlite3
from datetime import date, timedelta
from pathlib import Path
from unittest.mock import AsyncMock

import pytest

from src.agents.news_sentiment.scorer import SentimentScorer
from src.config import Settings
from src.core.pipeline_state import DuplicateRunError, PipelineStateMachine, PipelineStatus
from src.data_ingestion.openai_summarizer import OpenAISummarizer
from src.data_ingestion.storage import save_market_data
from src.feedback.trade_reader import TradeReader
from src.manager.manager import ResearchManagerV2


def _sample_candles(days: int = 40) -> list[dict]:
    start = date(2026, 11, 1)
    rows: list[dict] = []
    p = 24000.0
    for i in range(days):
        d = (start + timedelta(days=i)).isoformat()
        p += 15.0
        rows.append(
            {"timestamp": d, "open": p - 10, "high": p + 25, "low": p - 15, "close": p, "volume": 100000}
        )
    return rows


def test_angel_api_timeout_graceful_degradation(tmp_path: Path) -> None:
    """Angel API timeout falls back to cached market data marked STALE."""
    data_dir = tmp_path / "data"
    target_date = date.today().isoformat()
    save_market_data("NIFTY", target_date, _sample_candles(), base_dir=data_dir / "raw" / "market")

    async def failing_pipeline(settings: Settings, target_date: str | None = None) -> dict:
        raise TimeoutError("Angel API timed out")

    settings = Settings(
        data_dir=data_dir,
        processed_data_dir=data_dir / "processed",
        lvhub_db_path=data_dir / "lvhub.db",
        feedback_db_path=data_dir / "feedback" / "feedback.db",
        lvtrade_db_path=tmp_path / "missing_trades.db",
    )
    mgr = ResearchManagerV2(settings=settings, pipeline_fn=failing_pipeline)
    mgr.synthesizer.synthesize = AsyncMock(return_value=("Fallback brief.", ["Hold."], "mock"))

    res = asyncio.run(
        mgr.run_daily_research(symbol="NIFTY", target_date=target_date, data_is_fresh_override=True)
    )
    assert any("STALE" in w for w in res["brief"].warnings)
    assert res["brief"].trend.symbol == "NIFTY"


def test_tavily_empty_skips_sentiment_gracefully(tmp_path: Path) -> None:
    """When Tavily returns no news, sentiment completes cleanly as NEUTRAL with 0 articles."""
    data_dir = tmp_path / "data"
    target_date = date.today().isoformat()
    save_market_data("NIFTY", target_date, _sample_candles(), base_dir=data_dir / "raw" / "market")

    async def empty_news_pipeline(settings: Settings, target_date: str | None = None) -> dict:
        return {"date": target_date, "symbols_fetched": 1, "news_count": 0, "errors": []}

    settings = Settings(
        data_dir=data_dir,
        processed_data_dir=data_dir / "processed",
        lvhub_db_path=data_dir / "lvhub.db",
        feedback_db_path=data_dir / "feedback" / "feedback.db",
        lvtrade_db_path=tmp_path / "missing_trades.db",
    )
    mgr = ResearchManagerV2(settings=settings, pipeline_fn=empty_news_pipeline)
    mgr.tavily.fetch_nse_news = AsyncMock(return_value=[])
    mgr.synthesizer.synthesize = AsyncMock(return_value=("No news brief.", ["Wait."], "mock"))

    res = asyncio.run(
        mgr.run_daily_research(symbol="NIFTY", target_date=target_date, data_is_fresh_override=True)
    )
    assert res["brief"].sentiment.article_count == 0
    assert res["brief"].sentiment.overall_sentiment == "NEUTRAL"


def test_openai_rate_limited_uses_keyword_fallback() -> None:
    """OpenAI rate limit triggers keyword-based fallback scoring."""
    summarizer = OpenAISummarizer(api_key="test-key")
    summarizer.summarize_text = AsyncMock(side_effect=RuntimeError("429 Rate limit exceeded"))

    scorer = SentimentScorer(summarizer=summarizer)
    scored = asyncio.run(
        scorer.score_articles(
            [{"title": "NIFTY surges on strong rally and profit growth", "content": "Bullish breakout"}]
        )
    )
    assert len(scored) == 1
    assert scored[0]["scoring_method"] == "keyword_fallback"
    assert scored[0]["sentiment"] == "POSITIVE"


def test_trades_db_locked_skips_feedback_gracefully(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    """Locked LVTrade SQLite database returns empty results instead of crashing."""
    db_path = tmp_path / "locked_trades.db"
    db_path.write_text("", encoding="utf-8")

    def raise_locked(*args, **kwargs):
        raise sqlite3.OperationalError("database is locked")

    monkeypatch.setattr(sqlite3, "connect", raise_locked)
    reader = TradeReader(db_path)
    assert reader.get_recent_trades(days=7) == []
    assert reader.get_open_positions() == []


def test_pipeline_crash_recovery_and_duplicate_lock(tmp_path: Path) -> None:
    """Mid-run crash recovers completed steps on restart; duplicate concurrent trigger is blocked."""
    state_path = tmp_path / "pipeline_state.json"
    lock_path = tmp_path / "pipeline.lock"

    sm1 = PipelineStateMachine(state_path=state_path, lock_path=lock_path)
    sm1.start_run(run_date="2026-12-21", resume=False)
    sm1.mark_step_completed("data_pipeline", {"symbols_fetched": 3})

    # Duplicate trigger while lock held raises DuplicateRunError
    sm_dup = PipelineStateMachine(state_path=state_path, lock_path=lock_path)
    with pytest.raises(DuplicateRunError):
        sm_dup.start_run(run_date="2026-12-21", resume=True)

    # Simulate process crash cleanup of stale lock before restart
    sm1.release_lock()
    sm_recover = PipelineStateMachine(state_path=state_path, lock_path=lock_path)
    assert sm_recover.was_interrupted() is True
    sm_recover.start_run(run_date="2026-12-21", resume=True)
    assert sm_recover.is_step_completed("data_pipeline") is True
    assert sm_recover.get_step_output("data_pipeline") == {"symbols_fetched": 3}
    sm_recover.finish_run(PipelineStatus.COMPLETED)
    assert sm_recover.was_interrupted() is False
