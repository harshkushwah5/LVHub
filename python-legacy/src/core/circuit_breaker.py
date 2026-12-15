"""Thread-safe Circuit Breaker for external APIs (Angel One, Tavily, OpenAI)."""

from __future__ import annotations

import threading
import time
from collections.abc import Awaitable, Callable
from enum import Enum
from typing import Any, TypeVar

from src.core.logging import get_logger

logger = get_logger("lvhub.circuit_breaker")
T = TypeVar("T")


class CircuitState(str, Enum):
    CLOSED = "CLOSED"
    OPEN = "OPEN"
    HALF_OPEN = "HALF_OPEN"


class CircuitOpenError(RuntimeError):
    """Raised when a call is skipped because the circuit breaker is OPEN."""


class CircuitBreaker:
    """Tracks consecutive failures and opens after threshold until recovery timeout."""

    def __init__(
        self,
        name: str,
        failure_threshold: int = 5,
        recovery_timeout_seconds: float = 300.0,
        clock_fn: Callable[[], float] = time.monotonic,
    ) -> None:
        self.name = name
        self.failure_threshold = max(1, failure_threshold)
        self.recovery_timeout_seconds = max(0.0, recovery_timeout_seconds)
        self._clock_fn = clock_fn
        self._lock = threading.Lock()
        self._state = CircuitState.CLOSED
        self._consecutive_failures = 0
        self._opened_at: float | None = None
        self._half_open_probe_in_flight = False
        self._last_error: str | None = None

    @property
    def state(self) -> CircuitState:
        """Current circuit state, transitioning OPEN -> HALF_OPEN after recovery timeout."""
        with self._lock:
            self._maybe_transition_to_half_open_locked()
            return self._state

    def _maybe_transition_to_half_open_locked(self) -> None:
        if (
            self._state == CircuitState.OPEN
            and self._opened_at is not None
            and (self._clock_fn() - self._opened_at) >= self.recovery_timeout_seconds
        ):
            self._state = CircuitState.HALF_OPEN
            self._half_open_probe_in_flight = False
            logger.info("CircuitBreaker[%s]: OPEN -> HALF_OPEN", self.name)

    def before_call(self) -> None:
        """Verify whether a call may proceed, raising CircuitOpenError if OPEN."""
        with self._lock:
            self._maybe_transition_to_half_open_locked()
            if self._state == CircuitState.OPEN:
                raise CircuitOpenError(f"Circuit '{self.name}' is OPEN (last_error={self._last_error})")
            if self._state == CircuitState.HALF_OPEN:
                if self._half_open_probe_in_flight:
                    raise CircuitOpenError(f"Circuit '{self.name}' HALF_OPEN probe already in flight")
                self._half_open_probe_in_flight = True

    def record_success(self) -> None:
        """Record a successful call, closing the circuit if HALF_OPEN."""
        with self._lock:
            prev = self._state
            self._consecutive_failures = 0
            self._opened_at = None
            self._half_open_probe_in_flight = False
            self._last_error = None
            self._state = CircuitState.CLOSED
            if prev != CircuitState.CLOSED:
                logger.info("CircuitBreaker[%s]: %s -> CLOSED", self.name, prev.value)

    def record_failure(self, error: BaseException | str) -> None:
        """Record a failed call, opening the circuit at failure_threshold or on HALF_OPEN failure."""
        with self._lock:
            self._last_error = str(error)
            self._consecutive_failures += 1
            self._half_open_probe_in_flight = False
            if self._state == CircuitState.HALF_OPEN or self._consecutive_failures >= self.failure_threshold:
                prev = self._state
                self._state = CircuitState.OPEN
                self._opened_at = self._clock_fn()
                if prev != CircuitState.OPEN:
                    logger.warning(
                        "CircuitBreaker[%s]: %s -> OPEN (failures=%d, error=%s)",
                        self.name,
                        prev.value,
                        self._consecutive_failures,
                        self._last_error,
                    )

    def call(self, fn: Callable[..., T], *args: Any, **kwargs: Any) -> T:
        """Execute a synchronous callable protected by this circuit breaker."""
        self.before_call()
        try:
            res = fn(*args, **kwargs)
        except Exception as exc:
            self.record_failure(exc)
            raise
        self.record_success()
        return res

    async def call_async(self, fn: Callable[..., Awaitable[T]], *args: Any, **kwargs: Any) -> T:
        """Execute an async callable protected by this circuit breaker."""
        self.before_call()
        try:
            res = await fn(*args, **kwargs)
        except Exception as exc:
            self.record_failure(exc)
            raise
        self.record_success()
        return res

    def status(self) -> dict[str, Any]:
        """Return a JSON-serializable snapshot of circuit state."""
        with self._lock:
            self._maybe_transition_to_half_open_locked()
            return {
                "name": self.name,
                "state": self._state.value,
                "consecutive_failures": self._consecutive_failures,
                "failure_threshold": self.failure_threshold,
                "recovery_timeout_seconds": self.recovery_timeout_seconds,
                "last_error": self._last_error,
            }


class CircuitBreakerRegistry:
    """Registry managing circuit breakers for external LVHub services."""

    def __init__(self) -> None:
        self._breakers: dict[str, CircuitBreaker] = {
            "angel": CircuitBreaker("angel"),
            "tavily": CircuitBreaker("tavily"),
            "openai": CircuitBreaker("openai"),
        }

    def get(self, name: str) -> CircuitBreaker:
        key = name.lower()
        if key not in self._breakers:
            self._breakers[key] = CircuitBreaker(key)
        return self._breakers[key]

    def all_statuses(self) -> dict[str, dict[str, Any]]:
        return {k: cb.status() for k, cb in sorted(self._breakers.items())}


_DEFAULT_REGISTRY = CircuitBreakerRegistry()


def get_circuit_registry() -> CircuitBreakerRegistry:
    """Return the shared CircuitBreakerRegistry."""
    return _DEFAULT_REGISTRY
