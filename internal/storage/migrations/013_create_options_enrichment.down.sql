DROP TABLE IF EXISTS options_performance;
DROP TABLE IF EXISTS options_trades;
DROP TABLE IF EXISTS options_signals;

ALTER TABLE options_chain_snapshots
    DROP COLUMN IF EXISTS token,
    DROP COLUMN IF EXISTS lot_size,
    DROP COLUMN IF EXISTS spread_pct,
    DROP COLUMN IF EXISTS ask,
    DROP COLUMN IF EXISTS bid;
