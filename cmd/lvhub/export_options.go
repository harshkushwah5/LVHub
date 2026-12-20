package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/harshkushwah5/LVHub/internal/ops"
	"github.com/harshkushwah5/LVHub/internal/reports"
	"github.com/harshkushwah5/LVHub/internal/storage"
	"github.com/rs/zerolog/log"
)

// exportOptions writes the stored option chain snapshots of one symbol and date range to a CSV file.
func exportOptions(ctx context.Context, store *storage.Store, symbol, fromDate, toDate, out string) {
	// Writes the CSV and exits: no server, no agents.
	from, err1 := time.ParseInLocation("2006-01-02", fromDate, ops.IST())
	to, err2 := time.ParseInLocation("2006-01-02", toDate, ops.IST())
	if err1 != nil || err2 != nil || to.Before(from) {
		log.Fatal().Msg("export-options: --from and --to must be YYYY-MM-DD dates with from <= to")
	}
	f, err := os.Create(out)
	if err != nil {
		log.Fatal().Err(err).Msg("export-options: cannot create output file")
	}
	n, err := reports.ExportOptionsSnapshots(ctx, store, strings.ToUpper(symbol), from, to.Add(24*time.Hour-time.Nanosecond), f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		log.Fatal().Err(err).Msg("export-options failed")
	}
	fmt.Printf("Wrote %d option rows for %s, %s to %s, to %s\n", n, strings.ToUpper(symbol), fromDate, toDate, out)
}
