"""Data storage layer for raw market OHLCV CSVs and raw news JSON archives."""

from __future__ import annotations

import json
from datetime import UTC, date, datetime, timedelta
from pathlib import Path
from typing import Any

import pandas as pd

MARKET_CSV_COLUMNS = ["timestamp", "open", "high", "low", "close", "volume"]


def _normalize_date_str(value: str | date | datetime) -> str:
    if isinstance(value, datetime):
        return value.date().isoformat()
    if isinstance(value, date):
        return value.isoformat()
    return str(value)[:10]


def _expand_date_range(
    date_range: str | date | tuple[str | date, str | date] | list[str | date],
) -> list[str]:
    if isinstance(date_range, tuple) and len(date_range) == 2:
        start_d = date.fromisoformat(_normalize_date_str(date_range[0]))
        end_d = date.fromisoformat(_normalize_date_str(date_range[1]))
        if end_d < start_d:
            start_d, end_d = end_d, start_d
        days: list[str] = []
        cur = start_d
        while cur <= end_d:
            days.append(cur.isoformat())
            cur += timedelta(days=1)
        return days
    if isinstance(date_range, list):
        return [_normalize_date_str(d) for d in date_range]
    return [_normalize_date_str(date_range)]


def save_market_data(
    symbol: str,
    target_date: str | date | datetime,
    candles: list[dict[str, Any]] | pd.DataFrame,
    base_dir: str | Path = Path("data/raw/market"),
) -> Path:
    """Save market OHLCV candles as CSV in data/raw/market/{date}/{symbol}.csv."""
    date_str = _normalize_date_str(target_date)
    out_dir = Path(base_dir) / date_str
    out_dir.mkdir(parents=True, exist_ok=True)
    out_path = out_dir / f"{symbol.upper()}.csv"

    df = candles.copy() if isinstance(candles, pd.DataFrame) else pd.DataFrame(candles)
    if df.empty:
        df = pd.DataFrame(columns=MARKET_CSV_COLUMNS)
    else:
        for col in MARKET_CSV_COLUMNS:
            if col not in df.columns:
                df[col] = 0.0 if col != "timestamp" else ""
        df = df[MARKET_CSV_COLUMNS]

    df.to_csv(out_path, index=False)
    return out_path


def load_market_data(
    symbol: str,
    date_range: str | date | tuple[str | date, str | date] | list[str | date],
    base_dir: str | Path = Path("data/raw/market"),
) -> pd.DataFrame:
    """Load market OHLCV CSVs for a symbol across a date or date range into a DataFrame."""
    frames: list[pd.DataFrame] = []
    root = Path(base_dir)
    for d_str in _expand_date_range(date_range):
        csv_path = root / d_str / f"{symbol.upper()}.csv"
        if csv_path.is_file():
            df = pd.read_csv(csv_path)
            if not df.empty:
                frames.append(df)

    if not frames:
        return pd.DataFrame(columns=MARKET_CSV_COLUMNS)
    combined = pd.concat(frames, ignore_index=True)
    if "timestamp" in combined.columns:
        combined = combined.sort_values("timestamp").reset_index(drop=True)
    return combined


def save_news_data(
    target_date: str | date | datetime,
    articles: list[dict[str, Any]],
    base_dir: str | Path = Path("data/raw/news"),
    filename: str = "articles.json",
) -> Path:
    """Save raw news articles as JSON in data/raw/news/{date}/{filename}."""
    date_str = _normalize_date_str(target_date)
    out_dir = Path(base_dir) / date_str
    out_dir.mkdir(parents=True, exist_ok=True)
    out_path = out_dir / filename

    payload = {
        "date": date_str,
        "saved_at": datetime.now(UTC).isoformat(),
        "count": len(articles),
        "articles": articles,
    }
    out_path.write_text(json.dumps(payload, indent=2, default=str), encoding="utf-8")
    return out_path


def load_news_data(
    date_range: str | date | tuple[str | date, str | date] | list[str | date],
    base_dir: str | Path = Path("data/raw/news"),
    filename: str = "articles.json",
) -> list[dict[str, Any]]:
    """Load raw news articles across a date or date range."""
    articles: list[dict[str, Any]] = []
    root = Path(base_dir)
    for d_str in _expand_date_range(date_range):
        json_path = root / d_str / filename
        if json_path.is_file():
            raw = json.loads(json_path.read_text(encoding="utf-8"))
            if isinstance(raw, dict):
                articles.extend(raw.get("articles") or raw.get("results") or [])
            elif isinstance(raw, list):
                articles.extend(raw)
    return articles


def is_data_fresh(
    symbol: str,
    max_age_minutes: int = 30,
    base_dir: str | Path = Path("data/raw/market"),
    now: datetime | None = None,
) -> bool:
    """Return True if the latest stored market CSV for symbol was updated within max_age_minutes."""
    root = Path(base_dir)
    if not root.is_dir():
        return False

    matching = sorted(root.glob(f"*/{symbol.upper()}.csv"), reverse=True)
    if not matching:
        return False

    latest_file = max(matching, key=lambda p: p.stat().st_mtime)
    ref_now = now or datetime.now(UTC)
    file_mtime = datetime.fromtimestamp(latest_file.stat().st_mtime, tz=UTC)
    age_minutes = (ref_now - file_mtime).total_seconds() / 60.0
    return age_minutes <= max_age_minutes
