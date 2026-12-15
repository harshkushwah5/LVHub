CREATE TABLE IF NOT EXISTS paper_positions (
    id SERIAL PRIMARY KEY,
    signal_id INTEGER REFERENCES options_signals(id),
    symbol VARCHAR(20) NOT NULL,
    option_type VARCHAR(2) NOT NULL,
    strike REAL NOT NULL,
    expiry DATE NOT NULL,
    entry_premium REAL NOT NULL,
    lot_size INTEGER NOT NULL,
    lots INTEGER DEFAULT 1,
    stop_loss REAL NOT NULL,
    target REAL NOT NULL,
    current_premium REAL DEFAULT 0,
    unrealized_pnl REAL DEFAULT 0,
    realized_pnl REAL DEFAULT 0,
    status VARCHAR(20) DEFAULT 'open',
    opened_at TIMESTAMPTZ DEFAULT NOW(),
    closed_at TIMESTAMPTZ,
    close_reason TEXT,
    exit_premium REAL,
    last_tick_at TIMESTAMPTZ,
    metadata JSONB DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS idx_paper_status ON paper_positions(status);
CREATE INDEX IF NOT EXISTS idx_paper_symbol ON paper_positions(symbol);
CREATE INDEX IF NOT EXISTS idx_paper_opened ON paper_positions(opened_at DESC);

CREATE TABLE IF NOT EXISTS paper_position_ticks (
    id BIGSERIAL PRIMARY KEY,
    position_id INTEGER NOT NULL REFERENCES paper_positions(id) ON DELETE CASCADE,
    premium REAL NOT NULL,
    underlying_spot REAL,
    iv REAL,
    pnl REAL,
    tick_at TIMESTAMPTZ DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_paper_ticks_position ON paper_position_ticks(position_id, tick_at DESC);
