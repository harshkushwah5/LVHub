CREATE TABLE IF NOT EXISTS generated_strategies (
    id SERIAL PRIMARY KEY,
    name VARCHAR(100) NOT NULL UNIQUE,
    description TEXT DEFAULT '',
    spec JSONB NOT NULL,
    parent_id INTEGER REFERENCES generated_strategies(id),
    status VARCHAR(20) DEFAULT 'paper',
    created_by VARCHAR(50) DEFAULT 'manual',
    created_at TIMESTAMPTZ DEFAULT NOW(),
    promoted_at TIMESTAMPTZ,
    retired_at TIMESTAMPTZ,
    retire_reason TEXT
);
CREATE INDEX IF NOT EXISTS idx_strategies_status ON generated_strategies(status);
CREATE INDEX IF NOT EXISTS idx_strategies_created ON generated_strategies(created_at DESC);

CREATE TABLE IF NOT EXISTS strategy_evaluations (
    id BIGSERIAL PRIMARY KEY,
    strategy_id INTEGER NOT NULL REFERENCES generated_strategies(id) ON DELETE CASCADE,
    symbol VARCHAR(20) NOT NULL,
    market_state JSONB NOT NULL,
    fired BOOLEAN NOT NULL,
    direction VARCHAR(10),
    confidence REAL DEFAULT 0,
    evaluated_at TIMESTAMPTZ DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_evals_strategy ON strategy_evaluations(strategy_id, evaluated_at DESC);
CREATE INDEX IF NOT EXISTS idx_evals_fired ON strategy_evaluations(fired) WHERE fired = TRUE;

CREATE TABLE IF NOT EXISTS strategy_performance_log (
    id SERIAL PRIMARY KEY,
    strategy_id INTEGER NOT NULL REFERENCES generated_strategies(id) ON DELETE CASCADE,
    period_start DATE NOT NULL,
    period_end DATE NOT NULL,
    fires INTEGER DEFAULT 0,
    paper_trades INTEGER DEFAULT 0,
    wins INTEGER DEFAULT 0,
    losses INTEGER DEFAULT 0,
    total_pnl REAL DEFAULT 0,
    avg_pnl REAL DEFAULT 0,
    win_rate REAL DEFAULT 0,
    baseline_delta REAL DEFAULT 0,
    p_value REAL DEFAULT 1.0,
    computed_at TIMESTAMPTZ DEFAULT NOW(),
    UNIQUE(strategy_id, period_start, period_end)
);
CREATE INDEX IF NOT EXISTS idx_strat_perf_strategy ON strategy_performance_log(strategy_id);
