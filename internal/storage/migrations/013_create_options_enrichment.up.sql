-- Extend options_chain_snapshots with per-strike bid/ask tracking
ALTER TABLE options_chain_snapshots
    ADD COLUMN IF NOT EXISTS bid REAL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS ask REAL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS spread_pct REAL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS lot_size INTEGER DEFAULT 75,
    ADD COLUMN IF NOT EXISTS token VARCHAR(20);

-- Dedicated options_signals table (separate from generic agent_signals)
CREATE TABLE IF NOT EXISTS options_signals (
    id SERIAL PRIMARY KEY,
    symbol VARCHAR(20) NOT NULL,
    direction VARCHAR(10) NOT NULL,     -- "CE" / "PE" / "WAIT"
    confidence REAL DEFAULT 0,          -- 0-100 scale
    strike REAL DEFAULT 0,
    expiry DATE,
    premium REAL DEFAULT 0,
    lot_size INTEGER DEFAULT 75,
    stop_loss REAL DEFAULT 0,
    reason TEXT DEFAULT '',
    context JSONB DEFAULT '{}',
    created_at TIMESTAMPTZ DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_opt_signals_symbol ON options_signals(symbol);
CREATE INDEX IF NOT EXISTS idx_opt_signals_created ON options_signals(created_at DESC);

-- Options trades (executed from signals, tracked separately from strategy_results)
CREATE TABLE IF NOT EXISTS options_trades (
    id SERIAL PRIMARY KEY,
    signal_id INTEGER REFERENCES options_signals(id),
    symbol VARCHAR(20) NOT NULL,
    direction VARCHAR(10) NOT NULL,
    strike REAL NOT NULL,
    expiry DATE NOT NULL,
    entry_premium REAL,
    exit_premium REAL,
    lot_size INTEGER DEFAULT 75,
    lots INTEGER DEFAULT 1,
    pnl REAL DEFAULT 0,
    entry_time TIMESTAMPTZ,
    exit_time TIMESTAMPTZ,
    status VARCHAR(20) DEFAULT 'open',  -- "open" / "closed" / "cancelled"
    created_at TIMESTAMPTZ DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_opt_trades_status ON options_trades(status);
CREATE INDEX IF NOT EXISTS idx_opt_trades_symbol ON options_trades(symbol);

-- Options performance aggregation per symbol per period
CREATE TABLE IF NOT EXISTS options_performance (
    id SERIAL PRIMARY KEY,
    symbol VARCHAR(20) NOT NULL,
    period_start DATE NOT NULL,
    period_end DATE NOT NULL,
    total_trades INTEGER DEFAULT 0,
    wins INTEGER DEFAULT 0,
    losses INTEGER DEFAULT 0,
    total_pnl REAL DEFAULT 0,
    avg_pnl REAL DEFAULT 0,
    max_win REAL DEFAULT 0,
    max_loss REAL DEFAULT 0,
    win_rate REAL DEFAULT 0,
    updated_at TIMESTAMPTZ DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_opt_perf_symbol ON options_performance(symbol);
CREATE UNIQUE INDEX IF NOT EXISTS idx_opt_perf_unique ON options_performance(symbol, period_start, period_end);
