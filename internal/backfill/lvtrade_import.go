package backfill

import (
	"context"
	"database/sql"
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog"
	_ "modernc.org/sqlite"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

// LVTradeStore abstracts storage methods used by LVTradeImporter.
type LVTradeStore interface {
	BulkInsertHistoricalCandlesWithSource(ctx context.Context, candles []storage.HistoricalCandle, source string) (int, error)
	BulkInsertHistoricalOptionEOD(ctx context.Context, optRows []storage.HistoricalOptionEOD) (int, error)
	UpsertFIIDII(ctx context.Context, date time.Time, category string, buy, sell, net float64, fetchedAt *time.Time) (bool, error)
	RecordLVTradeImport(ctx context.Context, importType, sourcePath string, rowsRead, rowsInserted, rowsSkipped int, status, errMsg string) error
}

// LVTradeImporter imports LVTrade's local CSVs and read-only SQLite DBs into LVHub PostgreSQL.
type LVTradeImporter struct {
	store  LVTradeStore
	lvPath string
	log    zerolog.Logger
}

// NewLVTradeImporter constructs an LVTradeImporter.
func NewLVTradeImporter(store LVTradeStore, lvPath string, log zerolog.Logger) *LVTradeImporter {
	return &LVTradeImporter{store: store, lvPath: lvPath, log: log}
}

// ImportResult aggregates stats across all LVTrade data sources.
type ImportResult struct {
	HistoryCandles ImportStats `json:"history_candles"`
	ShadowCandles  ImportStats `json:"shadow_candles"`
	FIIDII         ImportStats `json:"fii_dii"`
	OptionObs      ImportStats `json:"option_obs"`
}

// ImportStats tracks files scanned and row counts for one import phase.
type ImportStats struct {
	FilesScanned int      `json:"files_scanned"`
	RowsRead     int      `json:"rows_read"`
	RowsInserted int      `json:"rows_inserted"`
	RowsSkipped  int      `json:"rows_skipped"`
	Errors       []string `json:"errors,omitempty"`
}

// ImportAll runs every importer. Failures in one source do not stop the others.
func (i *LVTradeImporter) ImportAll(ctx context.Context) (ImportResult, error) {
	if _, err := os.Stat(i.lvPath); err != nil {
		return ImportResult{}, fmt.Errorf("lvtrade path not accessible: %s (%w)", i.lvPath, err)
	}

	res := ImportResult{}
	res.HistoryCandles = i.importHistoryCSVs(ctx)
	res.ShadowCandles = i.importShadowLearningCandles(ctx)
	res.FIIDII = i.importFIIDIICSV(ctx)
	res.OptionObs = i.importOptionObservations(ctx)
	return res, nil
}

func (i *LVTradeImporter) importHistoryCSVs(ctx context.Context) ImportStats {
	stats := ImportStats{}
	historyDir := filepath.Join(i.lvPath, "history")
	entries, err := os.ReadDir(historyDir)
	if err != nil {
		stats.Errors = append(stats.Errors, fmt.Sprintf("read dir: %v", err))
		return stats
	}

	for _, entry := range entries {
		if ctx.Err() != nil {
			return stats
		}
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".csv") {
			continue
		}
		stats.FilesScanned++

		symbol := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
		path := filepath.Join(historyDir, entry.Name())

		fileStats, err := i.importOneCSV(ctx, path, symbol, "FIVE_MINUTE")
		stats.RowsRead += fileStats.RowsRead
		stats.RowsInserted += fileStats.RowsInserted
		stats.RowsSkipped += fileStats.RowsSkipped
		if err != nil {
			stats.Errors = append(stats.Errors, fmt.Sprintf("%s: %v", symbol, err))
		}

		if i.store != nil {
			if err := i.store.RecordLVTradeImport(ctx, "candles_csv", path, fileStats.RowsRead, fileStats.RowsInserted, fileStats.RowsSkipped, errToStatus(err), errToString(err)); err != nil {
				i.log.Warn().Err(err).Msg("record lvtrade import failed")
			}
		}
	}
	return stats
}

func (i *LVTradeImporter) importOneCSV(ctx context.Context, path, symbol, timeframe string) (ImportStats, error) {
	stats := ImportStats{}
	f, err := os.Open(path)
	if err != nil {
		return stats, err
	}
	defer f.Close() // opened for reading: nothing to recover from Close

	r := csv.NewReader(f)
	header, err := r.Read()
	if err != nil {
		return stats, fmt.Errorf("read header: %w", err)
	}

	idx := map[string]int{}
	for pos, col := range header {
		idx[strings.ToLower(strings.TrimSpace(col))] = pos
	}
	for _, n := range []string{"time", "open", "high", "low", "close", "volume"} {
		if _, ok := idx[n]; !ok {
			return stats, fmt.Errorf("missing column: %s", n)
		}
	}

	batch := make([]storage.HistoricalCandle, 0, 1000)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		if i.store != nil {
			n, err := i.store.BulkInsertHistoricalCandlesWithSource(ctx, batch, "lvtrade")
			if err != nil {
				stats.Errors = append(stats.Errors, err.Error())
			}
			stats.RowsInserted += n
			stats.RowsSkipped += len(batch) - n
		}
		batch = batch[:0]
	}

	for {
		if ctx.Err() != nil {
			flush()
			return stats, ctx.Err()
		}
		row, err := r.Read()
		if err != nil {
			if err == io.EOF {
				break
			}
			stats.RowsSkipped++
			continue
		}
		stats.RowsRead++

		c, parseErr := parseCandleRow(row, idx, symbol, timeframe)
		if parseErr != nil {
			stats.RowsSkipped++
			continue
		}
		batch = append(batch, c)
		if len(batch) >= 1000 {
			flush()
		}
	}
	flush()
	return stats, nil
}

func parseCandleRow(row []string, idx map[string]int, symbol, timeframe string) (storage.HistoricalCandle, error) {
	rawTime := strings.TrimSpace(row[idx["time"]])
	t, err := time.Parse("2006-01-02 15:04:05-07:00", rawTime)
	if err != nil {
		t, err = time.Parse("2006-01-02 15:04:05", rawTime)
		if err != nil {
			t, err = time.Parse(time.RFC3339, rawTime)
			if err != nil {
				return storage.HistoricalCandle{}, err
			}
		}
	}
	// A malformed price reads as 0 and the row is rejected just below; a malformed volume reads as 0.
	openPx, _ := strconv.ParseFloat(strings.TrimSpace(row[idx["open"]]), 64)
	highPx, _ := strconv.ParseFloat(strings.TrimSpace(row[idx["high"]]), 64)
	lowPx, _ := strconv.ParseFloat(strings.TrimSpace(row[idx["low"]]), 64)
	closePx, _ := strconv.ParseFloat(strings.TrimSpace(row[idx["close"]]), 64)
	vol, _ := strconv.ParseInt(strings.TrimSpace(row[idx["volume"]]), 10, 64)

	if openPx <= 0 || closePx <= 0 {
		return storage.HistoricalCandle{}, fmt.Errorf("zero price")
	}

	return storage.HistoricalCandle{
		Symbol:    symbol,
		Timeframe: timeframe,
		BarTime:   t.UTC(),
		Open:      openPx,
		High:      highPx,
		Low:       lowPx,
		Close:     closePx,
		Volume:    vol,
	}, nil
}

func (i *LVTradeImporter) importShadowLearningCandles(ctx context.Context) ImportStats {
	stats := ImportStats{}
	dbPath := filepath.Join(i.lvPath, "shadow_paper.db")
	if _, err := os.Stat(dbPath); err != nil {
		stats.Errors = append(stats.Errors, fmt.Sprintf("shadow_paper.db not found: %v", err))
		return stats
	}

	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(dbPath)+"?mode=ro")
	if err != nil {
		stats.Errors = append(stats.Errors, err.Error())
		return stats
	}
	defer db.Close() // opened for reading: nothing to recover from Close

	cols, err := discoverColumns(db, "learning_candles")
	if err != nil {
		stats.Errors = append(stats.Errors, fmt.Sprintf("discover learning_candles columns: %v", err))
		return stats
	}

	tsCol := pickFirst(cols, "ts", "time", "timestamp", "bar_time")
	oCol := pickFirst(cols, "open", "o")
	hCol := pickFirst(cols, "high", "h")
	lCol := pickFirst(cols, "low", "l")
	cCol := pickFirst(cols, "close", "c")
	vCol := pickFirst(cols, "volume", "vol", "v")
	symCol := pickFirst(cols, "symbol", "sym")

	if tsCol == "" || oCol == "" || cCol == "" {
		stats.Errors = append(stats.Errors, "learning_candles schema missing required columns")
		return stats
	}

	sel := fmt.Sprintf("SELECT %s, %s, %s, %s, %s, %s, %s FROM learning_candles",
		tsCol, oCol, nvl(hCol, oCol), nvl(lCol, oCol), cCol, nvl(vCol, "0"), nvl(symCol, "'NIFTY'"))
	rows, err := db.QueryContext(ctx, sel)
	if err != nil {
		stats.Errors = append(stats.Errors, err.Error())
		return stats
	}
	defer rows.Close() // read-only rows: nothing to recover from Close

	batch := make([]storage.HistoricalCandle, 0, 1000)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		if i.store != nil {
			n, err := i.store.BulkInsertHistoricalCandlesWithSource(ctx, batch, "lvtrade_shadow")
			if err != nil {
				stats.Errors = append(stats.Errors, err.Error())
			}
			stats.RowsInserted += n
			stats.RowsSkipped += len(batch) - n
		}
		batch = batch[:0]
	}

	for rows.Next() {
		stats.RowsRead++
		var ts any
		var o, h, l, c, v float64
		var sym string
		if err := rows.Scan(&ts, &o, &h, &l, &c, &v, &sym); err != nil {
			stats.RowsSkipped++
			continue
		}
		t := parseFlexibleTime(ts)
		if t.IsZero() || o <= 0 || c <= 0 {
			stats.RowsSkipped++
			continue
		}
		if sym == "" {
			sym = "NIFTY"
		}
		batch = append(batch, storage.HistoricalCandle{
			Symbol: sym, Timeframe: "ONE_MINUTE", BarTime: t.UTC(),
			Open: o, High: h, Low: l, Close: c, Volume: int64(v),
		})
		if len(batch) >= 1000 {
			flush()
		}
	}
	flush()

	if i.store != nil {
		if err := i.store.RecordLVTradeImport(ctx, "shadow_candles", dbPath, stats.RowsRead, stats.RowsInserted, stats.RowsSkipped, "ok", ""); err != nil {
			i.log.Warn().Err(err).Msg("record lvtrade import failed")
		}
	}
	return stats
}

func (i *LVTradeImporter) importFIIDIICSV(ctx context.Context) ImportStats {
	stats := ImportStats{}
	path := filepath.Join(i.lvPath, "fii_dii_history.csv")
	f, err := os.Open(path)
	if err != nil {
		stats.Errors = append(stats.Errors, err.Error())
		return stats
	}
	defer f.Close() // opened for reading: nothing to recover from Close

	r := csv.NewReader(f)
	header, err := r.Read()
	if err != nil {
		stats.Errors = append(stats.Errors, err.Error())
		return stats
	}

	idx := map[string]int{}
	for pos, col := range header {
		idx[strings.ToLower(strings.TrimSpace(col))] = pos
	}
	for _, col := range []string{"date", "category", "buyvalue", "sellvalue", "netvalue"} {
		if _, ok := idx[col]; !ok {
			stats.Errors = append(stats.Errors, fmt.Sprintf("fii_dii_history.csv missing column: %s", col))
			return stats
		}
	}

	for {
		if ctx.Err() != nil {
			return stats
		}
		row, err := r.Read()
		if err != nil {
			break
		}
		stats.RowsRead++

		dateStr := strings.TrimSpace(row[idx["date"]])
		d, perr := time.Parse("02-Jan-2006", dateStr)
		if perr != nil {
			d, perr = time.Parse("2006-01-02", dateStr)
			if perr != nil {
				stats.RowsSkipped++
				continue
			}
		}
		category := strings.TrimSpace(row[idx["category"]])
		// An empty value cell (the CSV has some) reads as 0.
		buy, _ := strconv.ParseFloat(strings.TrimSpace(row[idx["buyvalue"]]), 64)
		sell, _ := strconv.ParseFloat(strings.TrimSpace(row[idx["sellvalue"]]), 64)
		net, _ := strconv.ParseFloat(strings.TrimSpace(row[idx["netvalue"]]), 64)

		var fetched *time.Time
		if pos, ok := idx["fetched_at"]; ok && pos < len(row) {
			if t := parseFlexibleTime(strings.TrimSpace(row[pos])); !t.IsZero() {
				fetched = &t
			}
		}

		if i.store != nil {
			inserted, err := i.store.UpsertFIIDII(ctx, d, category, buy, sell, net, fetched)
			if err != nil {
				stats.Errors = append(stats.Errors, err.Error())
				stats.RowsSkipped++
				continue
			}
			if inserted {
				stats.RowsInserted++
			} else {
				stats.RowsSkipped++
			}
		} else {
			stats.RowsInserted++
		}
	}

	if i.store != nil {
		if err := i.store.RecordLVTradeImport(ctx, "fii_dii", path, stats.RowsRead, stats.RowsInserted, stats.RowsSkipped, "ok", ""); err != nil {
			i.log.Warn().Err(err).Msg("record lvtrade import failed")
		}
	}
	return stats
}

func (i *LVTradeImporter) importOptionObservations(ctx context.Context) ImportStats {
	stats := ImportStats{}
	dbPath := filepath.Join(i.lvPath, "nifty_options_shadow.db")
	if _, err := os.Stat(dbPath); err != nil {
		return stats
	}

	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(dbPath)+"?mode=ro")
	if err != nil {
		stats.Errors = append(stats.Errors, err.Error())
		return stats
	}
	defer db.Close() // opened for reading: nothing to recover from Close

	cols, err := discoverColumns(db, "option_observations")
	if err != nil {
		return stats
	}

	strikeCol := pickFirst(cols, "strike", "strike_price")
	expiryCol := pickFirst(cols, "expiry", "expiry_date")
	typeCol := pickFirst(cols, "option_type", "type", "cp_flag")
	priceCol := pickFirst(cols, "ltp", "close", "premium", "price")
	tsCol := pickFirst(cols, "observed_at", "ts", "timestamp")
	oiCol := pickFirst(cols, "oi", "open_interest")

	if strikeCol == "" || expiryCol == "" || typeCol == "" || priceCol == "" || tsCol == "" {
		stats.Errors = append(stats.Errors, "option_observations schema lacks required columns — skipping import")
		if i.store != nil {
			if err := i.store.RecordLVTradeImport(ctx, "option_obs", dbPath, 0, 0, 0, "partial", "schema unclear"); err != nil {
				i.log.Warn().Err(err).Msg("record lvtrade import failed")
			}
		}
		return stats
	}

	sel := fmt.Sprintf("SELECT %s, %s, %s, %s, %s, %s FROM option_observations",
		tsCol, expiryCol, strikeCol, typeCol, priceCol, nvl(oiCol, "0"))
	rows, err := db.QueryContext(ctx, sel)
	if err != nil {
		stats.Errors = append(stats.Errors, err.Error())
		return stats
	}
	defer rows.Close() // read-only rows: nothing to recover from Close

	var batch []storage.HistoricalOptionEOD
	for rows.Next() {
		stats.RowsRead++
		var tsRaw, expRaw any
		var strike, price float64
		var optType string
		var oi int64
		if err := rows.Scan(&tsRaw, &expRaw, &strike, &optType, &price, &oi); err != nil {
			stats.RowsSkipped++
			continue
		}
		td := parseFlexibleTime(tsRaw)
		exp := parseFlexibleTime(expRaw)
		if td.IsZero() || exp.IsZero() || strike <= 0 || price <= 0 {
			stats.RowsSkipped++
			continue
		}
		batch = append(batch, storage.HistoricalOptionEOD{
			TradeDate:  td.UTC(),
			Symbol:     "NIFTY",
			Expiry:     exp.UTC(),
			Strike:     strike,
			OptionType: strings.ToUpper(optType),
			Close:      price,
			OI:         oi,
		})
	}
	if i.store != nil && len(batch) > 0 {
		n, err := i.store.BulkInsertHistoricalOptionEOD(ctx, batch)
		if err != nil {
			stats.Errors = append(stats.Errors, err.Error())
		}
		stats.RowsInserted = n
		stats.RowsSkipped += len(batch) - n
	}

	if i.store != nil {
		if err := i.store.RecordLVTradeImport(ctx, "option_obs", dbPath, stats.RowsRead, stats.RowsInserted, stats.RowsSkipped, "ok", ""); err != nil {
			i.log.Warn().Err(err).Msg("record lvtrade import failed")
		}
	}
	return stats
}

func discoverColumns(db *sql.DB, table string) ([]string, error) {
	rows, err := db.Query(fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return nil, err
	}
	defer rows.Close() // read-only rows: nothing to recover from Close
	var cols []string
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			continue
		}
		cols = append(cols, name)
	}
	return cols, nil
}

func pickFirst(cols []string, candidates ...string) string {
	set := map[string]bool{}
	for _, c := range cols {
		set[strings.ToLower(c)] = true
	}
	for _, cand := range candidates {
		if set[strings.ToLower(cand)] {
			return cand
		}
	}
	return ""
}

func nvl(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func parseFlexibleTime(v any) time.Time {
	switch x := v.(type) {
	case time.Time:
		return x
	case string:
		for _, layout := range []string{
			time.RFC3339, "2006-01-02 15:04:05-07:00", "2006-01-02 15:04:05",
			"2006-01-02T15:04:05Z", "2006-01-02T15:04:05.000Z", "2006-01-02",
		} {
			if t, err := time.Parse(layout, x); err == nil {
				return t
			}
		}
	case int64:
		if x > 1e12 {
			return time.Unix(0, x*int64(time.Millisecond))
		}
		return time.Unix(x, 0)
	case float64:
		n := int64(x)
		if n > 1e12 {
			return time.Unix(0, n*int64(time.Millisecond))
		}
		return time.Unix(n, 0)
	}
	return time.Time{}
}

func errToStatus(err error) string {
	if err != nil {
		return "partial"
	}
	return "ok"
}

func errToString(err error) string {
	if err != nil {
		return err.Error()
	}
	return ""
}
