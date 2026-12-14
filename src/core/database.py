"""Database connector facade re-exporting SharedResearchCore (PostgreSQL + SQLite)."""

from src.core.shared_core import SharedResearchCore

__all__ = ["SharedResearchCore"]
