package storage

import "time"

// BackfillJob tracks a resumable historical backfill job in backfill_jobs.
type BackfillJob struct {
	ID             int        `json:"id"`
	JobType        string     `json:"job_type"`
	Symbol         string     `json:"symbol"`
	Timeframe      string     `json:"timeframe"`
	PeriodStart    time.Time  `json:"period_start"`
	PeriodEnd      time.Time  `json:"period_end"`
	Status         string     `json:"status"`
	RowsFetched    int        `json:"rows_fetched"`
	RowsStored     int        `json:"rows_stored"`
	LastCheckpoint *time.Time `json:"last_checkpoint,omitempty"`
	ErrorMessage   string     `json:"error_message,omitempty"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	CompletedAt    *time.Time `json:"completed_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
}

// HistoricalCandle represents a stored OHLCV bar in historical_candles.
type HistoricalCandle struct {
	ID        int64     `json:"id"`
	Symbol    string    `json:"symbol"`
	Timeframe string    `json:"timeframe"`
	BarTime   time.Time `json:"bar_time"`
	Open      float64   `json:"open"`
	High      float64   `json:"high"`
	Low       float64   `json:"low"`
	Close     float64   `json:"close"`
	Volume    int64     `json:"volume"`
}

// HistoricalOptionEOD represents a daily NSE F&O bhavcopy option contract in historical_option_eod.
type HistoricalOptionEOD struct {
	ID          int64     `json:"id"`
	TradeDate   time.Time `json:"trade_date"`
	Symbol      string    `json:"symbol"`
	Expiry      time.Time `json:"expiry"`
	Strike      float64   `json:"strike"`
	OptionType  string    `json:"option_type"`
	Open        float64   `json:"open"`
	High        float64   `json:"high"`
	Low         float64   `json:"low"`
	Close       float64   `json:"close"`
	SettlePrice float64   `json:"settle_price"`
	Volume      int64     `json:"volume"`
	OI          int64     `json:"oi"`
	ChangeOI    int64     `json:"change_oi"`
	ImpliedVol  *float64  `json:"implied_vol,omitempty"`
}

// HistoricalVIX represents a daily VIX bar in historical_vix.
type HistoricalVIX struct {
	TradeDate time.Time `json:"trade_date"`
	Open      float64   `json:"open"`
	High      float64   `json:"high"`
	Low       float64   `json:"low"`
	Close     float64   `json:"close"`
}

// SectorRec represents a daily sector index bar for historical_sector_eod.
type SectorRec struct {
	Open      float64 `json:"open"`
	High      float64 `json:"high"`
	Low       float64 `json:"low"`
	Close     float64 `json:"close"`
	ChangePct float64 `json:"change_pct"`
	Volume    int64   `json:"volume"`
}

// LVTradeImportRecord represents an audit row in lvtrade_imports.
type LVTradeImportRecord struct {
	ID           int       `json:"id"`
	ImportType   string    `json:"import_type"`
	SourcePath   string    `json:"source_path"`
	RowsRead     int       `json:"rows_read"`
	RowsInserted int       `json:"rows_inserted"`
	RowsSkipped  int       `json:"rows_skipped"`
	Status       string    `json:"status"`
	ErrorMessage string    `json:"error_message,omitempty"`
	ImportedAt   time.Time `json:"imported_at"`
}
