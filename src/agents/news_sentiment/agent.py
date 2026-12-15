"""News & Sentiment Agent v2 pipeline: Tavily/storage -> Scorer -> Filter -> Aggregator."""

from __future__ import annotations

import json
from datetime import UTC, date, datetime, timedelta
from pathlib import Path
from typing import Any

from src.agents.news_sentiment.aggregator import aggregate_sentiment
from src.agents.news_sentiment.filter import (
    deduplicate_news,
    extract_watchlist_mentions,
    filter_relevant_news,
    rank_by_impact,
)
from src.agents.news_sentiment.scorer import SentimentScorer
from src.core.cost_tracker import ApiCostTracker
from src.core.logging import get_logger
from src.data_ingestion.openai_summarizer import OpenAISummarizer
from src.data_ingestion.storage import load_news_data
from src.integrations.tavily_client import TavilyNewsClient, TavilyNotConfiguredError

logger = get_logger("lvhub.news_sentiment_v2")


class NewsSentimentAgentV2:
    """Real-news Sentiment Agent producing SentimentReport JSONs with cost tracking."""

    def __init__(
        self,
        tavily_client: TavilyNewsClient | None = None,
        openai_summarizer: OpenAISummarizer | None = None,
        raw_news_dir: str | Path = Path("data/raw/news"),
        processed_sentiment_dir: str | Path = Path("data/processed/sentiment"),
        cost_tracker: ApiCostTracker | None = None,
    ) -> None:
        self.tavily_client = tavily_client
        self.openai_summarizer = openai_summarizer
        self.raw_news_dir = Path(raw_news_dir)
        self.processed_sentiment_dir = Path(processed_sentiment_dir)
        self.cost_tracker = cost_tracker or ApiCostTracker()

    def _load_previous_score(self, current_date: str) -> float | None:
        cur = date.fromisoformat(current_date[:10])
        for offset in range(1, 8):
            prev_path = self.processed_sentiment_dir / f"{(cur - timedelta(days=offset)).isoformat()}.json"
            if prev_path.is_file():
                try:
                    raw = json.loads(prev_path.read_text(encoding="utf-8"))
                    return float(raw.get("report", raw).get("overall_score", 0.0))
                except Exception:
                    return None
        return None

    async def run(
        self,
        target_date: str | None = None,
        watchlist: list[str] | None = None,
        min_relevance: int = 30,
        articles: list[dict[str, Any]] | None = None,
    ) -> dict[str, Any]:
        """Run the full news -> score -> filter -> aggregate pipeline and persist JSON."""
        date_str = target_date or datetime.now(UTC).date().isoformat()
        raw_articles = (
            list(articles) if articles is not None else load_news_data(date_str, base_dir=self.raw_news_dir)
        )

        if not raw_articles and self.tavily_client is not None:
            try:
                raw_articles = await self.tavily_client.fetch_nse_news(
                    max_results=10,
                    save_dir=self.raw_news_dir,
                    target_date=date_str,
                )
                self.cost_tracker.record_tavily(1)
            except TavilyNotConfiguredError as exc:
                logger.warning("Tavily skipped in NewsSentimentAgentV2: %s", exc)

        deduped = deduplicate_news(raw_articles)
        scorer = SentimentScorer(summarizer=self.openai_summarizer, cost_tracker=self.cost_tracker)
        scored = await scorer.score_articles(deduped)
        relevant = filter_relevant_news(scored, min_relevance=min_relevance)
        ranked = rank_by_impact(relevant)
        flagged = extract_watchlist_mentions(
            ranked,
            watchlist=watchlist or ["NIFTY", "BANKNIFTY", "RELIANCE", "TCS", "INFY", "HDFCBANK"],
        )

        prev_score = self._load_previous_score(date_str)
        report = aggregate_sentiment(flagged, report_date=date_str, previous_score=prev_score)

        self.processed_sentiment_dir.mkdir(parents=True, exist_ok=True)
        out_path = self.processed_sentiment_dir / f"{date_str}.json"
        payload = {
            "date": date_str,
            "report": report.to_dict(),
            "articles": flagged,
            "cost": self.cost_tracker.summary(),
        }
        out_path.write_text(json.dumps(payload, indent=2), encoding="utf-8")

        logger.info(
            "NewsSentimentAgentV2 completed: articles=%d, sentiment=%s (%.2f), cost=$%.6f",
            report.article_count,
            report.overall_sentiment,
            report.overall_score,
            self.cost_tracker.estimated_cost,
        )
        return {**payload, "output_path": str(out_path)}
