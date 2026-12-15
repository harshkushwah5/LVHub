DROP TABLE IF EXISTS lvtrade_imports;
DROP TABLE IF EXISTS historical_fii_dii;
ALTER TABLE historical_candles DROP COLUMN IF EXISTS source;
