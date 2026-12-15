CREATE TABLE IF NOT EXISTS options_chain_snapshots (
    id SERIAL PRIMARY KEY,
    symbol VARCHAR(20) NOT NULL,
    expiry DATE NOT NULL,
    strike REAL NOT NULL,
    option_type VARCHAR(2) NOT NULL,
    oi INTEGER NOT NULL DEFAULT 0,
    volume INTEGER NOT NULL DEFAULT 0,
    iv REAL NOT NULL DEFAULT 0.0,
    ltp REAL NOT NULL DEFAULT 0.0,
    change_oi INTEGER NOT NULL DEFAULT 0,
    captured_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_options_chain_symbol_expiry ON options_chain_snapshots (symbol, expiry);
CREATE INDEX IF NOT EXISTS idx_options_chain_captured_at ON options_chain_snapshots (captured_at DESC);
