package reports

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"time"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

// ExportTrades writes strategy_results rows between from and to as CSV.
func ExportTrades(ctx context.Context, store *storage.Store, from, to time.Time, w io.Writer) error {
	cw := csv.NewWriter(w)
	defer cw.Flush()
	if err := cw.Write([]string{"id", "strategy_name", "symbol", "entry_price", "exit_price", "pnl", "tested_at"}); err != nil {
		return err
	}
	if store == nil {
		return nil
	}
	rows, err := store.GetStrategyPerformance(ctx, 500)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if (!from.IsZero() && r.TestedAt.Before(from)) || (!to.IsZero() && r.TestedAt.After(to)) {
			continue
		}
		if err := cw.Write([]string{
			fmt.Sprintf("%d", r.ID),
			r.StrategyName,
			r.Symbol,
			fmt.Sprintf("%.2f", r.EntryPrice),
			fmt.Sprintf("%.2f", r.ExitPrice),
			fmt.Sprintf("%.2f", r.PnL),
			r.TestedAt.Format(time.RFC3339),
		}); err != nil {
			return err
		}
	}
	return nil
}

// ExportSignals writes agent_signals rows between from and to as CSV.
func ExportSignals(ctx context.Context, store *storage.Store, from, to time.Time, w io.Writer) error {
	cw := csv.NewWriter(w)
	defer cw.Flush()
	if err := cw.Write([]string{"id", "agent_name", "signal_type", "symbol", "direction", "strength", "created_at"}); err != nil {
		return err
	}
	if store == nil {
		return nil
	}
	rows, err := store.GetActiveSignals(ctx, 500)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if (!from.IsZero() && r.CreatedAt.Before(from)) || (!to.IsZero() && r.CreatedAt.After(to)) {
			continue
		}
		if err := cw.Write([]string{
			fmt.Sprintf("%d", r.ID),
			r.AgentName,
			r.SignalType,
			r.Symbol,
			r.Direction,
			fmt.Sprintf("%.3f", r.Strength),
			r.CreatedAt.Format(time.RFC3339),
		}); err != nil {
			return err
		}
	}
	return nil
}

// ExportOptionsSnapshots writes options_chain_snapshots for symbol as CSV. With a zero from and to it
// writes the latest cycle only; otherwise every row captured in [from, to].
func ExportOptionsSnapshots(ctx context.Context, store *storage.Store, symbol string, from, to time.Time, w io.Writer) (int, error) {
	if store == nil {
		return 0, WriteOptionsCSV(nil, w)
	}
	var rows []storage.OptionsSnapshotRow
	var err error
	if from.IsZero() && to.IsZero() {
		rows, err = store.GetLatestOptionsSnapshot(ctx, symbol)
	} else {
		if to.IsZero() {
			to = time.Now()
		}
		rows, err = store.GetOptionsSnapshotsRange(ctx, symbol, from, to)
	}
	if err != nil {
		return 0, err
	}
	return len(rows), WriteOptionsCSV(rows, w)
}

// OptionsCSVHeader is the column order of WriteOptionsCSV. The first ten columns are unchanged
// from the original export; the rest were added with the dated export.
var OptionsCSVHeader = []string{"id", "symbol", "expiry", "strike", "option_type", "oi", "volume", "iv", "ltp", "captured_at",
	"change_oi", "bid", "ask", "spread_pct", "lot_size", "token"}

// WriteOptionsCSV writes snapshot rows as CSV.
func WriteOptionsCSV(rows []storage.OptionsSnapshotRow, w io.Writer) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(OptionsCSVHeader); err != nil {
		return err
	}
	for _, r := range rows {
		if err := cw.Write([]string{
			fmt.Sprintf("%d", r.ID),
			r.Symbol,
			r.Expiry.Format("2006-01-02"),
			fmt.Sprintf("%.2f", r.Strike),
			r.OptionType,
			fmt.Sprintf("%d", r.OI),
			fmt.Sprintf("%d", r.Volume),
			fmt.Sprintf("%.2f", r.IV),
			fmt.Sprintf("%.2f", r.LTP),
			r.CapturedAt.Format(time.RFC3339),
			fmt.Sprintf("%d", r.ChangeOI),
			fmt.Sprintf("%.2f", r.Bid),
			fmt.Sprintf("%.2f", r.Ask),
			fmt.Sprintf("%.4f", r.SpreadPct),
			fmt.Sprintf("%d", r.LotSize),
			r.Token,
		}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}
