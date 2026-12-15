-- Track outbound signals to LVTrade so we can match callbacks
CREATE TABLE IF NOT EXISTS lvtrade_outbound (
    id SERIAL PRIMARY KEY,
    lvhub_signal_id INTEGER UNIQUE NOT NULL,
    source_options_signal_id INTEGER REFERENCES options_signals(id),
    source_paper_position_id INTEGER REFERENCES paper_positions(id),
    symbol VARCHAR(20) NOT NULL,
    direction VARCHAR(10) NOT NULL,
    strategy VARCHAR(100),
    entry_price REAL,
    stop_loss REAL,
    target REAL,
    confidence REAL,
    lots_sent INTEGER DEFAULT 1,
    sent_at TIMESTAMPTZ DEFAULT NOW(),
    status VARCHAR(20) DEFAULT 'sent',
    lvtrade_order_id VARCHAR(100),
    last_update_at TIMESTAMPTZ,
    error_message TEXT
);
CREATE INDEX IF NOT EXISTS idx_outbound_signal_id ON lvtrade_outbound(lvhub_signal_id);
CREATE INDEX IF NOT EXISTS idx_outbound_status ON lvtrade_outbound(status);
CREATE INDEX IF NOT EXISTS idx_outbound_sent ON lvtrade_outbound(sent_at DESC);

-- Raw inbound callbacks for audit + replay protection
CREATE TABLE IF NOT EXISTS lvtrade_callbacks (
    id BIGSERIAL PRIMARY KEY,
    lvhub_signal_id INTEGER,
    callback_type VARCHAR(30) NOT NULL,
    payload JSONB NOT NULL,
    idempotency_key VARCHAR(100) UNIQUE,
    received_at TIMESTAMPTZ DEFAULT NOW(),
    applied BOOLEAN DEFAULT FALSE,
    apply_error TEXT
);
CREATE INDEX IF NOT EXISTS idx_callbacks_signal ON lvtrade_callbacks(lvhub_signal_id);
CREATE INDEX IF NOT EXISTS idx_callbacks_applied ON lvtrade_callbacks(applied) WHERE applied = FALSE;
