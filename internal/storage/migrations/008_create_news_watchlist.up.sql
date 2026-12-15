CREATE TABLE IF NOT EXISTS news_events (
    id SERIAL PRIMARY KEY,
    event_type VARCHAR(50) NOT NULL,
    headline TEXT NOT NULL,
    impact_score REAL DEFAULT 0,
    affected_symbols TEXT[],
    source VARCHAR(100),
    source_weight REAL DEFAULT 1.0,
    published_at TIMESTAMPTZ,
    captured_at TIMESTAMPTZ DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_news_type ON news_events(event_type);
CREATE INDEX IF NOT EXISTS idx_news_captured ON news_events(captured_at DESC);

CREATE TABLE IF NOT EXISTS watchlist (
    id SERIAL PRIMARY KEY,
    symbol VARCHAR(20) NOT NULL UNIQUE,
    added_reason TEXT,
    target_price REAL,
    stop_loss REAL,
    notes TEXT,
    is_active BOOLEAN DEFAULT TRUE,
    added_at TIMESTAMPTZ DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_watchlist_active ON watchlist(is_active) WHERE is_active = TRUE;
