"""Tests for ResearchManagerV2, DailyBriefSynthesizer, scheduler v2, and CLI run/brief/gate."""

from __future__ import annotations

import asyncio
import json
from datetime import date, datetime, timedelta
from pathlib import Path
from types import SimpleNamespace
from zoneinfo import ZoneInfo

from src.cli import main as cli_main
from src.core.config import Settings
from src.data_ingestion.openai_summarizer import OpenAISummarizer
from src.data_ingestion.storage import save_market_data, save_news_data
from src.manager.manager import ResearchManagerV2
from src.manager.synthesizer import DailyBriefSynthesizer
from src.scheduler import check_research_health, run_scheduled_research_v2
from src.schemas.daily_brief import DailyBrief
from src.schemas.sentiment import SentimentReport
from src.schemas.trend import TrendReport

IST = ZoneInfo("Asia/Kolkata")


def _seed_market_history(market_dir: Path, symbol: str = "NIFTY", end_date: str = "2026-12-15") -> None:
    end_d = date.fromisoformat(end_date)
    start_d = end_d - timedelta(days=64)
    candles = []
    for i in range(65):
        d = (start_d + timedelta(days=i)).isoformat()
        c = 24000.0 + i * 25.0
        candles.append(
            {
                "timestamp": f"{d}T15:30:00+05:30",
                "open": c - 10.0,
                "high": c + 20.0,
                "low": c - 20.0,
                "close": c,
                "volume": 100000,
            }
        )
    save_market_data(symbol, end_date, candles, base_dir=market_dir)


def test_synthesizer_openai_and_fallback() -> None:
    trend = TrendReport(
        "NIFTY", "2026-12-15", "BULLISH", 82, 24500.0, 24200.0, 64.0, 120.0, 28.0, 18.5, "Strong uptrend"
    )
    sent = SentimentReport(
        "2026-12-15", "POSITIVE", 0.65, 5, [], [], {"BROAD_MARKET": 0.65}, "IMPROVING", "Positive cues"
    )
    fb = {"total_trades": 4, "net_pnl": 850.0, "win_loss_ratio": 3.0}

    class _MockCompletions:
        async def create(self, **kwargs):
            return SimpleNamespace(
                choices=[
                    SimpleNamespace(
                        message=SimpleNamespace(
                            content=json.dumps(
                                {
                                    "synthesis": "NIFTY shows broad bullish momentum backed by positive news.",
                                    "recommendations": ["Follow trend breakouts", "Trail stops with ATR14"],
                                }
                            )
                        )
                    )
                ],
                usage=SimpleNamespace(prompt_tokens=80, completion_tokens=40, total_tokens=120),
            )

    ai_syn = DailyBriefSynthesizer(
        summarizer=OpenAISummarizer(
            api_key="sk-test",
            client=SimpleNamespace(chat=SimpleNamespace(completions=_MockCompletions())),
        )
    )
    text, recs, method = asyncio.run(ai_syn.synthesize(trend, sent, fb))
    assert method == "openai_gpt4o_mini"
    assert "bullish momentum" in text
    assert len(recs) == 2

    # Fallback when unconfigured
    fb_syn = DailyBriefSynthesizer(summarizer=None)
    text2, recs2, method2 = asyncio.run(fb_syn.synthesize(trend, sent, fb))
    assert method2 == "template_fallback"
    assert "BULLISH" in text2
    assert len(recs2) >= 2


def test_research_manager_v2_full_and_partial_failure(tmp_path: Path, capsys) -> None:
    data_dir = tmp_path / "data"
    proc_dir = data_dir / "processed"
    _seed_market_history(data_dir / "raw" / "market", "NIFTY", "2026-12-15")
    save_news_data(
        "2026-12-15",
        [
            {
                "title": "NIFTY rally continues on FII inflows",
                "summary": "NSE indices hit highs.",
                "source": "et.com",
            }
        ],
        base_dir=data_dir / "raw" / "news",
    )

    cfg = Settings(
        data_dir=data_dir,
        raw_data_dir=data_dir / "raw",
        processed_data_dir=proc_dir,
        lvtrade_db_path=tmp_path / "missing_trades.db",
        feedback_db_path=proc_dir / "feedback" / "feedback.db",
        lvhub_db_path=tmp_path / "lvhub.db",
    )

    async def _ok_pipeline(**kwargs):
        return {"status": "success", "errors": []}

    mgr = ResearchManagerV2(settings=cfg, pipeline_fn=_ok_pipeline)
    res = asyncio.run(mgr.run_daily_research(symbol="NIFTY", target_date="2026-12-15"))
    brief: DailyBrief = res["brief"]
    assert isinstance(brief, DailyBrief)
    assert brief.trend.trend == "BULLISH"
    assert res["gate_result"]["gate1_passed"] is True
    assert res["gate_result"]["gate2_status"] == "PENDING_HUMAN_APPROVAL"
    assert Path(res["brief_path"]).is_file()
    assert "trend_agent" in res["timings_ms"]

    # CLI brief & gate status
    assert cli_main(["brief"], settings=cfg) == 0
    brief_out = json.loads(capsys.readouterr().out)
    assert brief_out["date"] == "2026-12-15"

    assert cli_main(["gate", "status"], settings=cfg) == 0
    gate_out = json.loads(capsys.readouterr().out)
    assert gate_out["gate1_passed"] is True

    # Partial failure: sentiment agent raises, rest still run and Gate 1 remains isolated
    async def _broken_sentiment(**kwargs):
        raise RuntimeError("sentiment timeout")

    mgr.sentiment_agent.run = _broken_sentiment  # type: ignore[method-assign]
    res_partial = asyncio.run(mgr.run_daily_research(symbol="NIFTY", target_date="2026-12-15"))
    assert any("sentiment_agent failed" in w for w in res_partial["brief"].warnings)
    assert res_partial["brief"].trend.trend == "BULLISH"


def test_scheduler_v2_and_5pm_health_check(tmp_path: Path) -> None:
    cfg = Settings(processed_data_dir=tmp_path / "processed")
    state_file = tmp_path / "processed" / "scheduler_state.json"

    # Weekend skip
    sat = datetime(2026, 12, 19, 16, 30, tzinfo=IST)
    skipped = asyncio.run(run_scheduled_research_v2(cfg=cfg, now=sat, state_path=state_file))
    assert skipped["status"] == "skipped"

    # Weekday 5:05 PM IST without state file -> health alert
    wed_5pm = datetime(2026, 12, 16, 17, 5, tzinfo=IST)
    alert = check_research_health(cfg=cfg, now=wed_5pm, state_path=state_file)
    assert alert["healthy"] is False
    assert "ALERT" in alert["alert"]
