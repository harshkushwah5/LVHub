"""Tests for SentimentAggregator, NewsSentimentAgentV2, and CLI sentiment command."""

from __future__ import annotations

import asyncio
import json
from pathlib import Path

from src.agents.news_sentiment.agent import NewsSentimentAgentV2
from src.agents.news_sentiment.aggregator import aggregate_sentiment
from src.cli import main as cli_main
from src.core.config import Settings
from src.data_ingestion.storage import save_news_data
from src.schemas.sentiment import SentimentReport


def test_aggregate_sentiment_sectors_and_vs_yesterday() -> None:
    articles = [
        {
            "title": "HDFCBANK and BANKNIFTY rally on credit growth",
            "source": "et.com",
            "score": 0.8,
            "relevance": 90,
            "key_entities": ["BANKNIFTY", "HDFCBANK"],
        },
        {
            "title": "TCS gains on US deal wins",
            "source": "mint.com",
            "score": 0.6,
            "relevance": 80,
            "key_entities": ["TCS"],
        },
        {
            "title": "PHARMA stocks slip on USFDA warning",
            "source": "mc.com",
            "score": -0.5,
            "relevance": 70,
            "key_entities": ["PHARMA"],
        },
    ]

    rep = aggregate_sentiment(articles, report_date="2026-12-15", previous_score=0.10)
    assert isinstance(rep, SentimentReport)
    assert rep.overall_sentiment == "POSITIVE"
    assert rep.article_count == 3
    assert rep.sector_sentiment["BANKING"] == 0.8
    assert rep.sector_sentiment["IT"] == 0.6
    assert rep.sector_sentiment["PHARMA"] == -0.5
    assert rep.vs_yesterday == "IMPROVING"
    assert len(rep.top_bullish) == 2
    assert len(rep.top_bearish) == 1


def test_agent_v2_pipeline_and_cli_sentiment(tmp_path: Path, capsys) -> None:
    raw_dir = tmp_path / "raw"
    proc_dir = tmp_path / "processed"
    today = "2026-12-15"

    save_news_data(
        today,
        [
            {
                "title": "NIFTY bullish breakout on strong FII inflows",
                "summary": "NSE indices rally as banking and IT gain.",
                "source": "et.com",
            },
            {
                "title": "NIFTY bullish breakout on strong FII inflows!",
                "summary": "Duplicate headline.",
                "source": "mc.com",
            },
        ],
        base_dir=raw_dir / "news",
    )

    # Seed previous day's sentiment score as +0.80 so today's lower score is WORSENING or STABLE
    sent_dir = proc_dir / "sentiment"
    sent_dir.mkdir(parents=True, exist_ok=True)
    (sent_dir / "2026-12-14.json").write_text(
        json.dumps({"report": {"overall_score": 0.90}}),
        encoding="utf-8",
    )

    agent = NewsSentimentAgentV2(
        raw_news_dir=raw_dir / "news",
        processed_sentiment_dir=sent_dir,
    )
    res = asyncio.run(agent.run(target_date=today))
    assert Path(res["output_path"]).is_file()
    assert res["report"]["article_count"] == 1
    assert res["report"]["overall_sentiment"] == "POSITIVE"

    cfg = Settings(raw_data_dir=raw_dir, processed_data_dir=proc_dir)
    assert cli_main(["sentiment"], settings=cfg) == 0
    concise_out = json.loads(capsys.readouterr().out)
    assert "articles" not in concise_out
    assert "report" in concise_out

    assert cli_main(["sentiment", "--verbose"], settings=cfg) == 0
    verbose_out = json.loads(capsys.readouterr().out)
    assert "articles" in verbose_out
