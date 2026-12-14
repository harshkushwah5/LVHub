"""Risk analysis (VaR, CVaR, drawdown) and fractional Kelly position sizing."""

from __future__ import annotations

import numpy as np

from src.schemas.contracts import RiskSizingRecommendation, RiskSizingRequest


def _ewma_volatility(returns: np.ndarray, lam: float = 0.94, periods_per_year: int = 252) -> float:
    if len(returns) < 2:
        return 0.0
    var = float(np.var(returns, ddof=1))
    for ret in returns:
        var = lam * var + (1.0 - lam) * float(ret ** 2)
    return float(np.sqrt(max(var, 0.0) * periods_per_year))


def _max_drawdown(returns: np.ndarray) -> float:
    wealth = np.cumprod(1.0 + np.clip(returns, -0.99, 10.0))
    peaks = np.maximum.accumulate(wealth)
    drawdowns = (peaks - wealth) / np.where(peaks > 0, peaks, 1.0)
    return float(np.clip(np.max(drawdowns), 0.0, 1.0))


def analyze_risk_and_sizing(
    request: RiskSizingRequest,
    default_max_fraction: float = 0.20,
    kelly_multiplier: float = 0.25,
    confidence_level: float = 0.95,
    target_annual_vol: float = 0.25,
) -> RiskSizingRecommendation:
    """Compute tail risk metrics and volatility/Kelly-capped position sizing."""
    returns = np.asarray(request.returns, dtype=float)
    vol_annual = _ewma_volatility(returns)

    alpha = 1.0 - confidence_level
    var_quantile = float(np.quantile(returns, alpha))
    var_95 = max(0.0, -var_quantile)
    tail = returns[returns <= var_quantile]
    cvar_95 = max(var_95, -float(np.mean(tail))) if len(tail) > 0 else var_95

    max_dd = _max_drawdown(returns)

    # Full Kelly: f* = p - (1 - p) / b
    p = request.win_rate_estimate
    b = request.reward_to_risk_ratio
    kelly_raw = float(np.clip(p - (1.0 - p) / b, 0.0, 1.0))

    max_cap = request.max_position_fraction or default_max_fraction
    frac_kelly = kelly_raw * kelly_multiplier
    vol_scalar = min(1.5, target_annual_vol / max(vol_annual, 0.05))
    recommended_fraction = min(max_cap, frac_kelly * vol_scalar)

    warnings: list[str] = []
    if request.stop_loss_price is not None:
        stop_dist = abs(request.entry_price - request.stop_loss_price) / request.entry_price
        if stop_dist > 0.0:
            # Cap single-trade equity risk at 2% when a stop-loss is defined
            stop_capped = 0.02 / stop_dist
            if stop_capped < recommended_fraction:
                recommended_fraction = stop_capped
                warnings.append("Position size reduced to keep stop-loss equity risk <= 2.0%.")
        else:
            warnings.append("Stop-loss price equals entry price; stop-loss sizing cap ignored.")

    if kelly_raw == 0.0:
        warnings.append("Estimated edge is non-positive (Kelly <= 0); recommended size is 0.")
    if vol_annual > 0.60:
        warnings.append(f"Elevated annualized volatility ({vol_annual:.1%}); size scaled down.")
    if max_dd > 0.25:
        warnings.append(f"Historical drawdown reached {max_dd:.1%}; monitor risk limits closely.")

    recommended_fraction = float(np.clip(recommended_fraction, 0.0, max_cap))
    recommended_notional = request.portfolio_equity * recommended_fraction
    recommended_units = recommended_notional / request.entry_price

    return RiskSizingRecommendation(
        symbol=request.symbol,
        volatility_annualized=round(vol_annual, 4),
        var_95=round(var_95, 4),
        cvar_95=round(cvar_95, 4),
        max_drawdown=round(max_dd, 4),
        kelly_raw_fraction=round(kelly_raw, 4),
        recommended_position_fraction=round(recommended_fraction, 4),
        recommended_notional=round(recommended_notional, 2),
        recommended_units=round(recommended_units, 6),
        risk_warnings=warnings,
    )
