CREATE TABLE IF NOT EXISTS sector_data (
    id SERIAL PRIMARY KEY,
    sector_name VARCHAR(50) NOT NULL,
    index_value REAL,
    change_pct REAL,
    volume BIGINT DEFAULT 0,
    top_gainers JSONB DEFAULT '[]',
    top_losers JSONB DEFAULT '[]',
    captured_at TIMESTAMPTZ DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_sector_name ON sector_data(sector_name);
CREATE INDEX IF NOT EXISTS idx_sector_captured ON sector_data(captured_at DESC);

CREATE TABLE IF NOT EXISTS support_resistance_levels (
    id SERIAL PRIMARY KEY,
    symbol VARCHAR(20) NOT NULL,
    level_type VARCHAR(10) NOT NULL,
    price REAL NOT NULL,
    strength INTEGER DEFAULT 1,
    timeframe VARCHAR(10),
    identified_at TIMESTAMPTZ DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_sr_symbol ON support_resistance_levels(symbol);

CREATE TABLE IF NOT EXISTS market_breadth (
    id SERIAL PRIMARY KEY,
    advances INTEGER DEFAULT 0,
    declines INTEGER DEFAULT 0,
    unchanged INTEGER DEFAULT 0,
    advance_volume BIGINT DEFAULT 0,
    decline_volume BIGINT DEFAULT 0,
    new_highs INTEGER DEFAULT 0,
    new_lows INTEGER DEFAULT 0,
    captured_at TIMESTAMPTZ DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_breadth_captured ON market_breadth(captured_at DESC);
