"""JSON and MessagePack serialization utilities for queue messages."""

from __future__ import annotations

import json
from typing import Any, Literal

import msgpack
from pydantic import BaseModel

SerializationFormat = Literal["json", "msgpack"]


class MessageSerializer:
    """Serialize and deserialize Pydantic contracts or dicts using JSON or MessagePack."""

    def __init__(self, fmt: SerializationFormat = "json") -> None:
        if fmt not in ("json", "msgpack"):
            raise ValueError(f"Unsupported serialization format: {fmt}")
        self.fmt = fmt

    def dumps(self, message: BaseModel | dict[str, Any]) -> bytes:
        """Serialize a Pydantic model or dictionary into bytes."""
        payload = message.model_dump(mode="json") if isinstance(message, BaseModel) else message
        if self.fmt == "json":
            return json.dumps(payload, separators=(",", ":"), sort_keys=True).encode("utf-8")
        return msgpack.packb(payload, use_bin_type=True)

    def loads(self, raw: bytes) -> dict[str, Any]:
        """Deserialize raw bytes back into a Python dictionary."""
        if self.fmt == "json":
            data = json.loads(raw.decode("utf-8"))
        else:
            data = msgpack.unpackb(raw, raw=False)
        if not isinstance(data, dict):
            raise ValueError("Decoded payload must be a mapping")
        return data
