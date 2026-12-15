CREATE TABLE IF NOT EXISTS agent_signals (
    id SERIAL PRIMARY KEY,
    agent_name VARCHAR(50) NOT NULL,
    signal_type VARCHAR(20) NOT NULL,
    symbol VARCHAR(20) NOT NULL,
    direction VARCHAR(10) NOT NULL,
    strength REAL NOT NULL DEFAULT 0.0,
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_agent_signals_symbol ON agent_signals (symbol);
CREATE INDEX IF NOT EXISTS idx_agent_signals_created_at ON agent_signals (created_at DESC);
