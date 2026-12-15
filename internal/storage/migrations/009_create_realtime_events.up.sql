CREATE TABLE IF NOT EXISTS price_ticks (
    id BIGSERIAL PRIMARY KEY,
    symbol VARCHAR(20) NOT NULL,
    ltp REAL NOT NULL,
    volume BIGINT DEFAULT 0,
    bid REAL,
    ask REAL,
    tick_time TIMESTAMPTZ DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_ticks_symbol_time ON price_ticks(symbol, tick_time DESC);

CREATE TABLE IF NOT EXISTS oi_changes (
    id BIGSERIAL PRIMARY KEY,
    symbol VARCHAR(20) NOT NULL,
    strike REAL NOT NULL,
    option_type VARCHAR(2) NOT NULL,
    old_oi INTEGER DEFAULT 0,
    new_oi INTEGER DEFAULT 0,
    change_pct REAL DEFAULT 0,
    detected_at TIMESTAMPTZ DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_oi_changes_symbol ON oi_changes(symbol, detected_at DESC);

CREATE TABLE IF NOT EXISTS events_log (
    id BIGSERIAL PRIMARY KEY,
    event_type VARCHAR(50) NOT NULL,
    payload JSONB NOT NULL DEFAULT '{}',
    created_at TIMESTAMPTZ DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_events_type ON events_log(event_type);
CREATE INDEX IF NOT EXISTS idx_events_created ON events_log(created_at DESC);
