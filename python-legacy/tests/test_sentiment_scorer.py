"""Tests for batch OpenAI sentiment scorer, keyword fallback, and news filtering."""

from __future__ import annotations

import asyncio
import json
from types import SimpleNamespace

from src.agents.news_sentiment.filter import (
    deduplicate_news,
    extract_watchlist_mentions,
    filter_relevant_news,
    rank_by_impact,
)
from src.agents.news_sentiment.scorer import SentimentScorer
from src.core.cost_tracker import ApiCostTracker
from src.data_ingestion.openai_summarizer import OpenAISummarizer


def test_batch_openai_scoring_and_cost_tracking() -> None:
    call_count = 0

    class _MockBatchCompletions:
        async def create(self, **kwargs):
            nonlocal call_count
            call_count += 1
            payload = [
                {
                    "idx": i,
                    "sentiment": "POSITIVE" if i % 2 == 0 else "NEGATIVE",
                    "score": 0.7 if i % 2 == 0 else -0.4,
                    "relevance": 85,
                    "key_entities": ["NIFTY", "TCS"],
                }
                for i in range(10)
            ]
            return SimpleNamespace(
                choices=[SimpleNamespace(message=SimpleNamespace(content=json.dumps(payload)))],
                usage=SimpleNamespace(prompt_tokens=200, completion_tokens=100, total_tokens=300),
            )

    tracker = ApiCostTracker()
    summarizer = OpenAISummarizer(
        api_key="sk-test",
        client=SimpleNamespace(chat=SimpleNamespace(completions=_MockBatchCompletions())),
    )
    scorer = SentimentScorer(summarizer=summarizer, cost_tracker=tracker, batch_size=10)

    articles = [
        {
            "title": f"NSE NIFTY headline {i}",
            "summary": "TCS and NIFTY move on FII flows.",
            "source": "et.com",
        }
        for i in range(10)
    ]
    scored = asyncio.run(scorer.score_articles(articles))
    assert call_count == 1  # All 10 scored in 1 batch call
    assert len(scored) == 10
    assert scored[0]["scoring_method"] == "openai_batch"
    assert scored[0]["relevance"] == 85
    assert tracker.openai_tokens == 300


def test_keyword_fallback_when_openai_fails() -> None:
    class _FailingCompletions:
        async def create(self, **kwargs):
            raise RuntimeError("OpenAI rate limit")

    summarizer = OpenAISummarizer(
        api_key="sk-test",
        client=SimpleNamespace(chat=SimpleNamespace(completions=_FailingCompletions())),
    )
    scorer = SentimentScorer(summarizer=summarizer)
    articles = [
        {
            "title": "NIFTY rally continues on strong FII inflows",
            "summary": "NSE bulls push index to record high.",
        },
        {"title": "Banking selloff triggers drop", "summary": "Weak cues drag BANKNIFTY lower."},
    ]
    scored = asyncio.run(scorer.score_articles(articles))
    assert scored[0]["scoring_method"] == "keyword_fallback"
    assert scored[0]["sentiment"] == "POSITIVE"
    assert scored[0]["score"] > 0.0
    assert scored[1]["sentiment"] == "NEGATIVE"
    assert scored[1]["score"] < 0.0


def test_filter_rank_dedup_and_watchlist() -> None:
    articles = [
        {
            "title": "NIFTY surges 1% on IT rally",
            "score": 0.8,
            "relevance": 90,
            "key_entities": ["NIFTY", "TCS"],
        },
        {"title": "NIFTY surges 1% on IT rally!", "score": 0.7, "relevance": 80, "key_entities": ["NIFTY"]},
        {"title": "Unrelated global recipe blog", "score": 0.9, "relevance": 10, "key_entities": []},
        {
            "title": "RELIANCE drops on margin pressure",
            "score": -0.6,
            "relevance": 75,
            "key_entities": ["RELIANCE"],
        },
    ]
    deduped = deduplicate_news(articles)
    assert len(deduped) == 3

    relevant = filter_relevant_news(deduped, min_relevance=30)
    assert len(relevant) == 2

    ranked = rank_by_impact(relevant)
    assert ranked[0]["title"] == "NIFTY surges 1% on IT rally"

    flagged = extract_watchlist_mentions(ranked, watchlist=["TCS", "RELIANCE"])
    assert flagged[0]["watchlist_mentions"] == ["TCS"]
    assert flagged[1]["watchlist_mentions"] == ["RELIANCE"]
