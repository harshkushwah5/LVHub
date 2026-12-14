"""OpenAI summarization integration client facade."""

from src.data_ingestion.openai_summarizer import (
    OpenAINotConfiguredError,
    OpenAISummarizer,
)

__all__ = ["OpenAINotConfiguredError", "OpenAISummarizer"]
