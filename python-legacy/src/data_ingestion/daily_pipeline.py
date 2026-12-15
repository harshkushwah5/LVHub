"""Daily 4:00 PM IST real market & news data ingestion pipeline."""

from __future__ import annotations

from datetime import date, datetime
from pathlib import Path
from typing import Any
from zoneinfo import ZoneInfo

from src.core.config import Settings, get_settings
from src.core.logging import get_logger
from src.data_ingestion.angel_fetcher import AngelOneFetcher
from src.integrations.tavily_client import TavilyNewsClient, TavilyNotConfiguredError

IST = ZoneInfo("Asia/Kolkata")
logger = get_logger("lvhub.daily_pipeline")

# Known NSE fixed holidays (expandable via config/calendar if needed)
DEFAULT_NSE_HOLIDAYS: set[str] = {
    "2026-01-26",
    "2026-05-01",
    "2026-08-15",
    "2026-10-02",
    "2026-12-25",
}


def is_nse_market_closed(
    target_date: str | date | datetime | None = None,
    holidays: set[str] | None = None,
) -> bool:
    """Return True if target_date is a weekend or an NSE holiday."""
    if isinstance(target_date, datetime):
        d = target_date.astimezone(IST).date()
    elif isinstance(target_date, date):
        d = target_date
    elif isinstance(target_date, str):
        d = date.fromisoformat(target_date[:10])
    else:
        d = datetime.now(IST).date()

    if d.weekday() >= 5:
        return True
    holiday_set = holidays if holidays is not None else DEFAULT_NSE_HOLIDAYS
    return d.isoformat() in holiday_set


async def run_daily_pipeline(
    settings: Settings | None = None,
    angel_fetcher: AngelOneFetcher | None = None,
    tavily_client: TavilyNewsClient | None = None,
    target_date: str | None = None,
    holidays: set[str] | None = None,
    watchlist_path: str | Path | None = None,
) -> dict[str, Any]:
    """Orchestrate daily Angel One market data + Tavily NSE news fetch at 16:00 IST."""
    cfg = settings or get_settings()
    date_str = target_date or datetime.now(IST).date().isoformat()
    schedule_str = f"{cfg.pipeline_schedule_hour:02d}:{cfg.pipeline_schedule_minute:02d} IST"

    if is_nse_market_closed(date_str, holidays=holidays):
        logger.info("Skipping daily pipeline for %s: NSE market closed.", date_str)
        return {
            "date": date_str,
            "status": "skipped_market_closed",
            "market_closed": True,
            "symbols_fetched": 0,
            "news_count": 0,
            "errors": [],
            "schedule_ist": schedule_str,
        }

    errors: list[str] = []
    market_result: dict[str, Any] = {"symbols": {}, "fetched_count": 0, "errors": []}
    symbols_fetched = 0

    fetcher = angel_fetcher or AngelOneFetcher(
        lvtrade_env_path=cfg.lvtrade_env_path,
        raw_market_dir=Path(cfg.data_dir) / "raw" / "market",
    )
    try:
        market_result = await fetcher.fetch_indices(
            symbols=cfg.market_symbols,
            target_date=date_str,
        )
        symbols_fetched = int(market_result.get("fetched_count", 0))
        errors.extend(market_result.get("errors") or [])

        # If Angel One succeeded with 0 errors but returned 0 candles across all symbols, treat as market holiday/closed
        all_no_data = (
            symbols_fetched == 0
            and not market_result.get("errors")
            and bool(market_result.get("symbols"))
            and all(s.get("status") == "no_data" for s in market_result["symbols"].values())
        )
        if all_no_data:
            logger.info("No candles returned for %s; skipping rest of pipeline (market closed).", date_str)
            return {
                "date": date_str,
                "status": "skipped_market_closed",
                "market_closed": True,
                "symbols_fetched": 0,
                "news_count": 0,
                "errors": errors,
                "market_result": market_result,
                "schedule_ist": schedule_str,
            }

        if watchlist_path is not None and Path(watchlist_path).is_file():
            wl_res = await fetcher.fetch_watchlist_data(
                watchlist_path=watchlist_path,
                target_date=date_str,
            )
            market_result["watchlist"] = wl_res
            errors.extend(wl_res.get("errors") or [])
    except Exception as exc:
        logger.error("Market data fetch failed: %s", exc)
        errors.append(f"market_fetch: {exc}")

    news_count = 0
    news_client = tavily_client or TavilyNewsClient(
        api_key=cfg.tavily_api_key,
        base_url=cfg.tavily_base_url,
        timeout_seconds=cfg.tavily_timeout_seconds,
        cache_ttl_seconds=cfg.tavily_cache_ttl_seconds,
    )
    try:
        articles = await news_client.fetch_nse_news(
            query=cfg.news_queries,
            max_results=10,
            save_dir=Path(cfg.data_dir) / "raw" / "news",
            target_date=date_str,
        )
        news_count = len(articles)
    except TavilyNotConfiguredError as exc:
        logger.warning("Tavily skipped: %s", exc)
        errors.append(f"news_fetch: {exc}")
    except Exception as exc:
        logger.error("News fetch failed: %s", exc)
        errors.append(f"news_fetch: {exc}")

    status = "success" if not errors else ("partial" if (symbols_fetched > 0 or news_count > 0) else "failed")
    logger.info(
        "Daily pipeline %s for %s: symbols_fetched=%d, news_count=%d, errors=%d",
        status,
        date_str,
        symbols_fetched,
        news_count,
        len(errors),
    )
    return {
        "date": date_str,
        "status": status,
        "market_closed": False,
        "symbols_fetched": symbols_fetched,
        "news_count": news_count,
        "errors": errors,
        "market_result": market_result,
        "schedule_ist": schedule_str,
    }
