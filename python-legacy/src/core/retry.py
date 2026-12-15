"""Exponential backoff retry decorator with jitter for sync and async API calls."""

from __future__ import annotations

import asyncio
import functools
import inspect
import random
import time
from collections.abc import Awaitable, Callable
from typing import Any, ParamSpec, TypeVar

from src.core.logging import get_logger

logger = get_logger("lvhub.retry")
P = ParamSpec("P")
T = TypeVar("T")


def retry(
    max_attempts: int = 3,
    backoff: float = 2.0,
    exceptions: tuple[type[BaseException], ...] = (Exception,),
    jitter: float = 0.2,
    sleep_fn: Callable[[float], Any] | None = None,
) -> Callable[[Callable[P, T]], Callable[P, T]]:
    """Retry a sync or async function with exponential backoff and jitter."""
    if max_attempts < 1:
        raise ValueError("max_attempts must be >= 1")

    def _compute_delay(attempt: int) -> float:
        base = float(backoff) ** (attempt - 1) if attempt > 1 else 1.0
        if backoff <= 0:
            base = 0.0
        jitter_mult = 1.0 + random.uniform(0.0, max(0.0, jitter))
        return base * jitter_mult

    def decorator(func: Callable[P, T]) -> Callable[P, T]:
        if inspect.iscoroutinefunction(func):

            @functools.wraps(func)
            async def async_wrapper(*args: P.args, **kwargs: P.kwargs) -> Any:
                sleeper = sleep_fn or asyncio.sleep
                for attempt in range(1, max_attempts + 1):
                    try:
                        return await func(*args, **kwargs)
                    except exceptions as exc:
                        if attempt >= max_attempts:
                            exc.add_note(
                                f"Retry exhausted after {max_attempts} attempts in {func.__qualname__}: {exc}"
                            )
                            raise
                        delay = _compute_delay(attempt)
                        logger.warning(
                            "Retry %d/%d for %s after error (%s); sleeping %.2fs",
                            attempt,
                            max_attempts,
                            func.__qualname__,
                            exc,
                            delay,
                        )
                        res = sleeper(delay)
                        if inspect.isawaitable(res):
                            await res
                raise RuntimeError("Unreachable retry state")

            return async_wrapper  # type: ignore[return-value]

        @functools.wraps(func)
        def sync_wrapper(*args: P.args, **kwargs: P.kwargs) -> T:
            sleeper = sleep_fn or time.sleep
            for attempt in range(1, max_attempts + 1):
                try:
                    return func(*args, **kwargs)
                except exceptions as exc:
                    if attempt >= max_attempts:
                        exc.add_note(
                            f"Retry exhausted after {max_attempts} attempts in {func.__qualname__}: {exc}"
                        )
                        raise
                    delay = _compute_delay(attempt)
                    logger.warning(
                        "Retry %d/%d for %s after error (%s); sleeping %.2fs",
                        attempt,
                        max_attempts,
                        func.__qualname__,
                        exc,
                        delay,
                    )
                    sleeper(delay)
            raise RuntimeError("Unreachable retry state")

        return sync_wrapper

    return decorator


async def retry_async_call(
    fn: Callable[[], Awaitable[T]],
    max_attempts: int = 3,
    backoff: float = 2.0,
    exceptions: tuple[type[BaseException], ...] = (Exception,),
    jitter: float = 0.2,
    sleep_fn: Callable[[float], Awaitable[None]] = asyncio.sleep,
) -> T:
    """Execute an async callable with retry + exponential backoff."""
    decorated = retry(
        max_attempts=max_attempts,
        backoff=backoff,
        exceptions=exceptions,
        jitter=jitter,
        sleep_fn=sleep_fn,
    )(fn)
    return await decorated()
