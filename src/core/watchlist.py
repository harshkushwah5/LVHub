"""Watchlist management backed by config/watchlist.yaml."""

from __future__ import annotations

from dataclasses import asdict, dataclass
from datetime import UTC, datetime
from pathlib import Path
from typing import Any


@dataclass
class WatchlistItem:
    """Single stock tracked in LVHub's watchlist."""

    symbol: str
    token: str
    sector: str
    added: str
    reason: str = ""

    def to_dict(self) -> dict[str, Any]:
        return asdict(self)


def _parse_watchlist_yaml(text: str) -> list[dict[str, Any]]:
    try:
        import yaml  # type: ignore[import-untyped]

        loaded = yaml.safe_load(text)
        if isinstance(loaded, dict) and isinstance(loaded.get("watchlist"), list):
            return [dict(item) for item in loaded["watchlist"] if isinstance(item, dict)]
        return []
    except ImportError:
        pass

    items: list[dict[str, Any]] = []
    current: dict[str, Any] | None = None
    for raw_line in text.splitlines():
        stripped = raw_line.strip()
        if not stripped or stripped.startswith("#") or stripped == "watchlist:":
            continue
        if stripped.startswith("- "):
            if current is not None:
                items.append(current)
            current = {}
            rest = stripped[2:].strip()
            if ":" in rest:
                k, v = rest.split(":", 1)
                current[k.strip()] = v.strip().strip('"').strip("'")
        elif current is not None and ":" in stripped:
            k, v = stripped.split(":", 1)
            current[k.strip()] = v.strip().strip('"').strip("'")
    if current is not None:
        items.append(current)
    return items


def _dump_watchlist_yaml(items: list[WatchlistItem]) -> str:
    lines = ["watchlist:"]
    for item in items:
        lines.append(f"  - symbol: {item.symbol}")
        lines.append(f'    token: "{item.token}"')
        lines.append(f"    sector: {item.sector}")
        lines.append(f'    added: "{item.added}"')
        safe_reason = item.reason.replace('"', "'")
        lines.append(f'    reason: "{safe_reason}"')
    lines.append("")
    return "\n".join(lines)


class WatchlistManager:
    """CRUD manager for LVHub stock watchlist persisted in YAML."""

    def __init__(self, yaml_path: str | Path = Path("config/watchlist.yaml")) -> None:
        self.yaml_path = Path(yaml_path)

    def get_watchlist(self) -> list[WatchlistItem]:
        """Load and return all WatchlistItem entries from YAML."""
        if not self.yaml_path.is_file():
            return []
        raw_items = _parse_watchlist_yaml(self.yaml_path.read_text(encoding="utf-8"))
        return [
            WatchlistItem(
                symbol=str(it.get("symbol", "")).upper(),
                token=str(it.get("token", "")),
                sector=str(it.get("sector", "GENERAL")).upper(),
                added=str(it.get("added", "")),
                reason=str(it.get("reason", "")),
            )
            for it in raw_items
            if it.get("symbol")
        ]

    def _save_watchlist(self, items: list[WatchlistItem]) -> None:
        self.yaml_path.parent.mkdir(parents=True, exist_ok=True)
        self.yaml_path.write_text(_dump_watchlist_yaml(items), encoding="utf-8")

    def add_to_watchlist(
        self,
        symbol: str,
        token: str = "",
        sector: str = "GENERAL",
        reason: str = "",
    ) -> WatchlistItem:
        """Add or update a stock in the watchlist and persist to YAML."""
        sym = symbol.upper().strip()
        items = [it for it in self.get_watchlist() if it.symbol != sym]
        new_item = WatchlistItem(
            symbol=sym,
            token=str(token),
            sector=sector.upper().strip() or "GENERAL",
            added=datetime.now(UTC).date().isoformat(),
            reason=reason,
        )
        items.append(new_item)
        self._save_watchlist(items)
        return new_item

    def remove_from_watchlist(self, symbol: str) -> bool:
        """Remove a symbol from the watchlist; return True if removed."""
        sym = symbol.upper().strip()
        existing = self.get_watchlist()
        filtered = [it for it in existing if it.symbol != sym]
        if len(filtered) == len(existing):
            return False
        self._save_watchlist(filtered)
        return True

    def get_by_sector(self, sector: str) -> list[WatchlistItem]:
        """Filter watchlist items by sector name (case-insensitive)."""
        sec = sector.upper().strip()
        return [it for it in self.get_watchlist() if it.sector == sec]
