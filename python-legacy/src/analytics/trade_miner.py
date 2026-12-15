"""Historical trade log mining for strategy diagnostics and edge attribution."""

from __future__ import annotations

from collections import defaultdict

from src.schemas.contracts import StrategyMiningInsight, TradeMiningRequest, TradeRecord


def _max_consecutive_losses(trades: list[TradeRecord]) -> int:
    max_streak = 0
    current = 0
    for trade in sorted(trades, key=lambda t: t.exit_time):
        if trade.pnl < 0:
            current += 1
            max_streak = max(max_streak, current)
        else:
            current = 0
    return max_streak


def mine_trade_history(request: TradeMiningRequest) -> StrategyMiningInsight:
    """Mine historical trade logs to extract expectancy, streaks, and regime breakdown."""
    filtered = (
        request.trades
        if request.strategy_id == "all"
        else [t for t in request.trades if t.strategy_id == request.strategy_id]
    )

    if not filtered:
        return StrategyMiningInsight(
            strategy_id=request.strategy_id,
            total_trades=0,
            win_rate=0.0,
            profit_factor=0.0,
            expectancy_per_trade=0.0,
            total_net_pnl=0.0,
            max_consecutive_losses=0,
            recommendations=["No trades matched the requested strategy_id."],
        )

    total = len(filtered)
    wins = [t.pnl for t in filtered if t.pnl > 0]
    losses = [abs(t.pnl) for t in filtered if t.pnl < 0]

    win_rate = len(wins) / total
    gross_profit = sum(wins)
    gross_loss = sum(losses)
    if gross_loss > 0:
        profit_factor = gross_profit / gross_loss
    elif gross_profit > 0:
        profit_factor = 99.0
    else:
        profit_factor = 0.0

    total_net_pnl = sum(t.pnl for t in filtered)
    expectancy = total_net_pnl / total
    max_streak = _max_consecutive_losses(filtered)

    symbol_pnl: dict[str, float] = defaultdict(float)
    regime_groups: dict[str, list[TradeRecord]] = defaultdict(list)
    for trade in filtered:
        symbol_pnl[trade.symbol] += trade.pnl
        regime_key = trade.regime_at_entry.value if trade.regime_at_entry else "unknown"
        regime_groups[regime_key].append(trade)

    best_symbol = max(symbol_pnl, key=lambda sym: symbol_pnl[sym])
    worst_symbol = min(symbol_pnl, key=lambda sym: symbol_pnl[sym])

    regime_breakdown: dict[str, dict[str, float]] = {}
    for regime_name, r_trades in regime_groups.items():
        r_wins = sum(1 for t in r_trades if t.pnl > 0)
        r_pnl = sum(t.pnl for t in r_trades)
        regime_breakdown[regime_name] = {
            "trades": float(len(r_trades)),
            "win_rate": round(r_wins / len(r_trades), 4),
            "avg_pnl": round(r_pnl / len(r_trades), 4),
            "total_pnl": round(r_pnl, 4),
        }

    recommendations: list[str] = []
    if expectancy <= 0:
        recommendations.append("Negative or flat expectancy detected; review entry filters and fee drag.")
    if max_streak >= 5:
        recommendations.append(
            f"Observed {max_streak} consecutive losses; add drawdown cooldown circuit breaker."
        )
    for regime_name, stats in regime_breakdown.items():
        if stats["trades"] >= 3 and stats["avg_pnl"] < 0:
            recommendations.append(
                f"Disable or down-size entries during '{regime_name}' regime (avg_pnl={stats['avg_pnl']})."
            )
    if symbol_pnl[worst_symbol] < 0:
        recommendations.append(
            f"Review execution slippage or signal quality on {worst_symbol} (net_pnl={round(symbol_pnl[worst_symbol], 2)})."
        )
    if not recommendations:
        recommendations.append(
            "Strategy edge is positive across observed trades; continue shadow/live tracking."
        )

    return StrategyMiningInsight(
        strategy_id=request.strategy_id,
        total_trades=total,
        win_rate=round(win_rate, 4),
        profit_factor=round(profit_factor, 4),
        expectancy_per_trade=round(expectancy, 4),
        total_net_pnl=round(total_net_pnl, 4),
        max_consecutive_losses=max_streak,
        best_symbol=best_symbol,
        worst_symbol=worst_symbol,
        regime_breakdown=regime_breakdown,
        recommendations=recommendations,
    )
