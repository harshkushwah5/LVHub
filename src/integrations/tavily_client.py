"""Tavily search integration client facade."""

from src.data_ingestion.tavily_news import TavilyNewsClient, TavilyNotConfiguredError

__all__ = ["TavilyNewsClient", "TavilyNotConfiguredError"]
