"""Async event bus with in-memory PoC implementation and Kafka adapter contract."""

from __future__ import annotations

import logging
from collections import defaultdict, deque
from collections.abc import Awaitable, Callable
from dataclasses import dataclass, field
from typing import Any, Protocol

from pydantic import BaseModel

from src.messaging.serializer import MessageSerializer, SerializationFormat

logger = logging.getLogger(__name__)

MessageHandler = Callable[[dict[str, Any]], Awaitable[None]]


@dataclass
class DeadLetterRecord:
    """Captured failure record routed to the dead-letter queue."""

    topic: str
    raw_payload: bytes
    error: str


@dataclass
class EventBusStats:
    """Operational counters for observability."""

    published_count: int = 0
    delivered_count: int = 0
    deduplicated_count: int = 0
    dlq_count: int = 0
    topic_history: dict[str, list[dict[str, Any]]] = field(default_factory=lambda: defaultdict(list))


class EventBus(Protocol):
    """Transport-agnostic async pub/sub interface."""

    async def publish(self, topic: str, message: BaseModel | dict[str, Any]) -> None:
        """Publish a message to a named topic."""

    def subscribe(self, topic: str, handler: MessageHandler) -> None:
        """Register an async consumer handler for a topic."""


class InMemoryEventBus:
    """In-memory async pub/sub bus with deduplication and dead-letter queue support."""

    def __init__(
        self,
        serializer_format: SerializationFormat = "json",
        dedup_window: int = 1000,
    ) -> None:
        self._serializer = MessageSerializer(serializer_format)
        self._subscribers: dict[str, list[MessageHandler]] = defaultdict(list)
        self._seen_ids: deque[str] = deque(maxlen=dedup_window)
        self._seen_set: set[str] = set()
        self.dlq: list[DeadLetterRecord] = []
        self.stats = EventBusStats()

    def subscribe(self, topic: str, handler: MessageHandler) -> None:
        """Attach an async callback to a topic."""
        self._subscribers[topic].append(handler)

    def _is_duplicate(self, event_id: str | None) -> bool:
        if not event_id:
            return False
        if event_id in self._seen_set:
            return True
        if len(self._seen_ids) == self._seen_ids.maxlen and self._seen_ids.maxlen:
            evicted = self._seen_ids.popleft()
            self._seen_set.discard(evicted)
        self._seen_ids.append(event_id)
        self._seen_set.add(event_id)
        return False

    async def publish(self, topic: str, message: BaseModel | dict[str, Any]) -> None:
        """Serialize, deduplicate, and dispatch message to topic subscribers."""
        raw = self._serializer.dumps(message)
        decoded = self._serializer.loads(raw)

        event_id = decoded.get("event_id")
        if self._is_duplicate(event_id):
            self.stats.deduplicated_count += 1
            return

        self.stats.published_count += 1
        self.stats.topic_history[topic].append(decoded)

        for handler in self._subscribers.get(topic, []):
            try:
                await handler(decoded)
                self.stats.delivered_count += 1
            except Exception as exc:
                logger.exception("Handler failed for topic=%s event_id=%s", topic, event_id)
                self.dlq.append(DeadLetterRecord(topic=topic, raw_payload=raw, error=str(exc)))
                self.stats.dlq_count += 1


class KafkaEventBusAdapter:
    """Adapter contract for Apache Kafka in staging/production deployments."""

    def __init__(self, bootstrap_servers: str, serializer_format: SerializationFormat = "json") -> None:
        self.bootstrap_servers = bootstrap_servers
        self.serializer = MessageSerializer(serializer_format)

    async def publish(self, topic: str, message: BaseModel | dict[str, Any]) -> None:
        raise NotImplementedError(
            "Install aiokafka/confluent-kafka and configure Kafka brokers to use KafkaEventBusAdapter"
        )

    def subscribe(self, topic: str, handler: MessageHandler) -> None:
        raise NotImplementedError(
            "Install aiokafka/confluent-kafka and configure Kafka brokers to use KafkaEventBusAdapter"
        )
