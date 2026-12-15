CREATE TABLE IF NOT EXISTS strategy_results (
    id SERIAL PRIMARY KEY,
    strategy_name VARCHAR(100) NOT NULL,
    symbol VARCHAR(20) NOT NULL,
    entry_price REAL NOT NULL DEFAULT 0.0,
    exit_price REAL NOT NULL DEFAULT 0.0,
    pnl REAL NOT NULL DEFAULT 0.0,
    result JSONB NOT NULL DEFAULT '{}'::jsonb,
    tested_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_strategy_results_name ON strategy_results (strategy_name);
CREATE INDEX IF NOT EXISTS idx_strategy_results_tested_at ON strategy_results (tested_at DESC);
