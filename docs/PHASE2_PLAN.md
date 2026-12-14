# LVHub — Phase 2 Plan

## Goals
1. **Portal UI for Release Gate Approvals**:
   - Lightweight FastAPI + HTML/HTMX dashboard on `/portal` for reviewing pending Gate 2 recommendations, viewing strategy metrics, and approving/rejecting with audit comments.
2. **Telegram Notifications**:
   - Replace `notify_telegram_placeholder()` in `src/scheduler.py` with async Telegram Bot API delivery for daily research summaries and Gate 1/2 alerts.
3. **Oracle Cloud Deployment**:
   - Containerized deployment on Oracle Cloud Always Free ARM/AMD VM using `docker-compose.yml` + managed PostgreSQL + systemd/cron backup.
4. **Additional Specialized Agents**:
   - Deeper integration of `RiskAgent` (portfolio-level VaR/CVaR alerts) and `TradeAnalysisAgent` (regime-specific edge decay diagnostics) into the daily CLI & scheduler cycle.
5. **LVTrade Integration (Controlled Auto-Apply)**:
   - Allow LVTrade to poll `/api/v1/lvtrade/recommendations` for **Gate-2-approved** parameter updates and shadow-test them before live promotion.
6. **Performance Benchmarking**:
   - Track end-to-end pipeline latency, DB query timings, and strategy backtest throughput across 50+ NSE symbols.
