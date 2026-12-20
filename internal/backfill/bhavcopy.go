package backfill

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

// BhavcopyRunner downloads and parses NSE F&O daily bhavcopy archives.
type BhavcopyRunner struct {
	httpClient *http.Client
	store      BackfillStorer
	userAgent  string
	dayPause   time.Duration
	urlFn      func(time.Time) string
	log        zerolog.Logger
}

// NewBhavcopyRunner constructs a BhavcopyRunner.
func NewBhavcopyRunner(httpClient *http.Client, store BackfillStorer, log zerolog.Logger) *BhavcopyRunner {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &BhavcopyRunner{
		httpClient: httpClient,
		store:      store,
		userAgent:  "Mozilla/5.0 LVHub-Backfill/1.0",
		dayPause:   1 * time.Second,
		urlFn:      bhavcopyURL,
		log:        log,
	}
}

func bhavcopyURL(date time.Time) string {
	return fmt.Sprintf(
		"https://archives.nseindia.com/content/historical/DERIVATIVES/%d/%s/fo%02d%s%dbhav.csv.zip",
		date.Year(),
		strings.ToUpper(date.Format("Jan")),
		date.Day(),
		strings.ToUpper(date.Format("Jan")),
		date.Year(),
	)
}

// Run fetches one trading day at a time, skipping weekends and 404 holidays.
func (r *BhavcopyRunner) Run(ctx context.Context, job Job) (int, int, time.Time, error) {
	start := job.PeriodStart
	if job.LastCheckpoint != nil && job.LastCheckpoint.After(start) {
		start = job.LastCheckpoint.AddDate(0, 0, 1)
	}

	totalFetched := 0
	totalStored := 0
	lastCheckpoint := start

	for d := start; !d.After(job.PeriodEnd); d = d.AddDate(0, 0, 1) {
		if ctx.Err() != nil {
			return totalFetched, totalStored, lastCheckpoint, ctx.Err()
		}
		if d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
			lastCheckpoint = d
			continue
		}

		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, r.urlFn(d), nil)
		if reqErr != nil {
			r.log.Warn().Err(reqErr).Time("date", d).Msg("bhavcopy request not built, continuing")
			continue
		}
		req.Header.Set("User-Agent", r.userAgent)
		resp, err := r.httpClient.Do(req)
		if err != nil {
			r.log.Warn().Err(err).Time("date", d).Msg("bhavcopy fetch failed, continuing")
			continue
		}
		if resp.StatusCode == http.StatusNotFound {
			_ = resp.Body.Close() // response already read: nothing to do if Close fails
			lastCheckpoint = d
			continue
		}
		if resp.StatusCode != http.StatusOK {
			_ = resp.Body.Close() // response already read: nothing to do if Close fails
			r.log.Warn().Int("status", resp.StatusCode).Time("date", d).Msg("bhavcopy non-200")
			continue
		}

		rows, err := parseBhavcopyZip(resp.Body)
		_ = resp.Body.Close() // response already read: nothing to do if Close fails
		if err != nil {
			return totalFetched, totalStored, lastCheckpoint, fmt.Errorf("parse %s: %w", d.Format("2006-01-02"), err)
		}

		filtered := filterIndexOptions(rows)
		totalFetched += len(filtered)

		n, err := r.store.BulkInsertHistoricalOptionEOD(ctx, filtered)
		if err != nil {
			return totalFetched, totalStored, lastCheckpoint, fmt.Errorf("store: %w", err)
		}
		totalStored += n
		lastCheckpoint = d
		if err := r.store.UpdateJobProgress(ctx, job.ID, d, totalFetched, totalStored); err != nil {
			r.log.Warn().Err(err).Msg("update job progress failed")
		}

		if r.dayPause > 0 {
			time.Sleep(r.dayPause)
		}
	}

	return totalFetched, totalStored, lastCheckpoint, nil
}

func parseBhavcopyZip(body io.Reader) ([]storage.HistoricalOptionEOD, error) {
	raw, err := io.ReadAll(body)
	if err != nil {
		return nil, err
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, err
	}
	for _, f := range zr.File {
		if !strings.HasSuffix(strings.ToLower(f.Name), ".csv") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close() // opened for reading: nothing to recover from Close

		cr := csv.NewReader(rc)
		headers, err := cr.Read()
		if err != nil {
			return nil, err
		}
		colIdx := make(map[string]int, len(headers))
		for i, h := range headers {
			colIdx[strings.TrimSpace(h)] = i
		}

		var out []storage.HistoricalOptionEOD
		for {
			rec, err := cr.Read()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			get := func(name string) string {
				if idx, ok := colIdx[name]; ok && idx < len(rec) {
					return strings.TrimSpace(rec[idx])
				}
				return ""
			}
			exp, expErr := parseNSEDate(get("EXPIRY_DT"))
			td, tdErr := parseNSEDate(get("TIMESTAMP"))
			if expErr != nil || tdErr != nil {
				continue // a row without a valid trade date and expiry cannot be stored
			}
			// NSE leaves price, volume and OI cells blank for contracts that did not trade: they read as 0.
			strike, _ := strconv.ParseFloat(get("STRIKE_PR"), 64)
			openPx, _ := strconv.ParseFloat(get("OPEN"), 64)
			highPx, _ := strconv.ParseFloat(get("HIGH"), 64)
			lowPx, _ := strconv.ParseFloat(get("LOW"), 64)
			closePx, _ := strconv.ParseFloat(get("CLOSE"), 64)
			settlePx, _ := strconv.ParseFloat(get("SETTLE_PR"), 64)
			vol, _ := strconv.ParseInt(get("CONTRACTS"), 10, 64)
			oi, _ := strconv.ParseInt(get("OPEN_INT"), 10, 64)
			chgOI, _ := strconv.ParseInt(get("CHG_IN_OI"), 10, 64)

			out = append(out, storage.HistoricalOptionEOD{
				TradeDate:   td,
				Symbol:      strings.ToUpper(get("SYMBOL")),
				Expiry:      exp,
				Strike:      strike,
				OptionType:  strings.ToUpper(get("OPTION_TYP")),
				Open:        openPx,
				High:        highPx,
				Low:         lowPx,
				Close:       closePx,
				SettlePrice: settlePx,
				Volume:      vol,
				OI:          oi,
				ChangeOI:    chgOI,
			})
		}
		return out, nil
	}
	return nil, fmt.Errorf("no csv file found in zip")
}

func parseNSEDate(s string) (time.Time, error) {
	for _, layout := range []string{"02-Jan-2006", "2-Jan-2006", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized date: %s", s)
}

func filterIndexOptions(rows []storage.HistoricalOptionEOD) []storage.HistoricalOptionEOD {
	out := make([]storage.HistoricalOptionEOD, 0, len(rows))
	for _, r := range rows {
		if (r.Symbol == "NIFTY" || r.Symbol == "BANKNIFTY") && (r.OptionType == "CE" || r.OptionType == "PE") {
			out = append(out, r)
		}
	}
	return out
}
