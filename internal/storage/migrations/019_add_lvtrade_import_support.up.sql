-- Add source tracking to historical_candles (so we know what came from LVTrade vs Angel)
ALTER TABLE historical_candles
    ADD COLUMN IF NOT EXISTS source VARCHAR(30) DEFAULT 'angel';

CREATE INDEX IF NOT EXISTS idx_hcandles_source ON historical_candles(source);

-- New table: FII/DII history
CREATE TABLE IF NOT EXISTS historical_fii_dii (
    id SERIAL PRIMARY KEY,
    trade_date DATE NOT NULL,
    category VARCHAR(20) NOT NULL,
    buy_value REAL DEFAULT 0,
    sell_value REAL DEFAULT 0,
    net_value REAL DEFAULT 0,
    fetched_at TIMESTAMPTZ,
    UNIQUE(trade_date, category)
);
CREATE INDEX IF NOT EXISTS idx_fii_dii_date ON historical_fii_dii(trade_date DESC);

-- Track LVTrade imports separately for audit
CREATE TABLE IF NOT EXISTS lvtrade_imports (
    id SERIAL PRIMARY KEY,
    import_type VARCHAR(50) NOT NULL,
    source_path TEXT NOT NULL,
    rows_read INTEGER DEFAULT 0,
    rows_inserted INTEGER DEFAULT 0,
    rows_skipped INTEGER DEFAULT 0,
    status VARCHAR(20) DEFAULT 'ok',
    error_message TEXT,
    imported_at TIMESTAMPTZ DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_lvtrade_imports_type ON lvtrade_imports(import_type);
