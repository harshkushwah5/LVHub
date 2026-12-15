"""News & Sentiment Agent v2 package."""

from src.agents.news_sentiment.agent import NewsSentimentAgentV2
from src.agents.news_sentiment.aggregator import aggregate_sentiment
from src.agents.news_sentiment.filter import (
    deduplicate_news,
    extract_watchlist_mentions,
    filter_relevant_news,
    rank_by_impact,
)
from src.agents.news_sentiment.scorer import SentimentScorer, keyword_score_article

__all__ = [
    "NewsSentimentAgentV2",
    "SentimentScorer",
    "aggregate_sentiment",
    "deduplicate_news",
    "extract_watchlist_mentions",
    "filter_relevant_news",
    "keyword_score_article",
    "rank_by_impact",
]
