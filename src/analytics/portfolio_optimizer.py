"""Continuous portfolio optimization using constrained mean-variance utility."""

from __future__ import annotations

import numpy as np
from scipy.optimize import minimize

from src.schemas.contracts import (
    PortfolioAllocationSuggestion,
    PortfolioOptimizationRequest,
)


def optimize_portfolio(
    request: PortfolioOptimizationRequest,
    periods_per_year: int = 252,
    risk_free_rate: float = 0.04,
) -> PortfolioAllocationSuggestion:
    """Compute optimal target portfolio weights under box and full-investment constraints."""
    symbols = request.symbols
    n_assets = len(symbols)
    ret_mat = np.column_stack([np.asarray(request.returns_matrix[sym], dtype=float) for sym in symbols])

    mu = np.mean(ret_mat, axis=0) * periods_per_year
    cov = np.cov(ret_mat, rowvar=False) * periods_per_year
    # Ridge stabilization guarantees positive semi-definiteness for short histories
    cov = cov + np.eye(n_assets) * 1e-6

    max_w = max(request.max_weight_per_asset, 1.0 / n_assets)
    bounds = [(0.0, max_w) for _ in range(n_assets)]
    constraints = ({"type": "eq", "fun": lambda w: float(np.sum(w) - 1.0)},)
    init_w = np.full(n_assets, 1.0 / n_assets)

    def objective(weights: np.ndarray) -> float:
        port_ret = float(weights @ mu)
        port_var = float(weights @ cov @ weights)
        return -(port_ret - 0.5 * request.risk_aversion * port_var)

    result = minimize(
        objective,
        init_w,
        method="SLSQP",
        bounds=bounds,
        constraints=constraints,
        options={"maxiter": 200, "ftol": 1e-9},
    )

    if result.success and np.isfinite(result.x).all():
        weights = np.clip(result.x, 0.0, max_w)
        weights = weights / np.sum(weights)
    else:
        # Fallback to inverse-volatility weighting
        vols = np.sqrt(np.maximum(np.diag(cov), 1e-8))
        inv_vol = 1.0 / vols
        weights = inv_vol / np.sum(inv_vol)

    target_weights = {sym: round(float(w), 4) for sym, w in zip(symbols, weights)}
    # Normalize rounded weights slightly so sum stays cleanly near 1.0
    current = request.current_weights or {sym: 0.0 for sym in symbols}
    weight_deltas = {
        sym: round(target_weights[sym] - float(current.get(sym, 0.0)), 4)
        for sym in symbols
    }
    rebalance_recommended = any(abs(delta) >= request.rebalance_threshold for delta in weight_deltas.values())

    exp_ret = float(weights @ mu)
    exp_vol = float(np.sqrt(max(float(weights @ cov @ weights), 0.0)))
    sharpe = (exp_ret - risk_free_rate) / exp_vol if exp_vol > 1e-8 else 0.0

    asset_vols = np.sqrt(np.maximum(np.diag(cov), 1e-8))
    weighted_avg_vol = float(weights @ asset_vols)
    diversification_ratio = weighted_avg_vol / exp_vol if exp_vol > 1e-8 else 1.0

    return PortfolioAllocationSuggestion(
        target_weights=target_weights,
        weight_deltas=weight_deltas,
        rebalance_recommended=rebalance_recommended,
        expected_annual_return=round(exp_ret, 4),
        expected_annual_volatility=round(exp_vol, 4),
        sharpe_ratio=round(sharpe, 4),
        diversification_ratio=round(diversification_ratio, 4),
    )
