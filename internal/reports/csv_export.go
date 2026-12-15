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
		_ = cw.Write([]string{
			fmt.Sprintf("%d", r.ID),
			r.StrategyName,
			r.Symbol,
			fmt.Sprintf("%.2f", r.EntryPrice),
			fmt.Sprintf("%.2f", r.ExitPrice),
			fmt.Sprintf("%.2f", r.PnL),
			r.TestedAt.Format(time.RFC3339),
		})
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
		_ = cw.Write([]string{
			fmt.Sprintf("%d", r.ID),
			r.AgentName,
			r.SignalType,
			r.Symbol,
			r.Direction,
			fmt.Sprintf("%.3f", r.Strength),
			r.CreatedAt.Format(time.RFC3339),
		})
	}
	return nil
}

// ExportOptionsSnapshots writes options_chain_snapshots for symbol as CSV.
func ExportOptionsSnapshots(ctx context.Context, store *storage.Store, symbol string, w io.Writer) error {
	cw := csv.NewWriter(w)
	defer cw.Flush()
	if err := cw.Write([]string{"id", "symbol", "expiry", "strike", "option_type", "oi", "volume", "iv", "ltp", "captured_at"}); err != nil {
		return err
	}
	if store == nil {
		return nil
	}
	rows, err := store.GetLatestOptionsSnapshot(ctx, symbol)
	if err != nil {
		return err
	}
	for _, r := range rows {
		_ = cw.Write([]string{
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
		})
	}
	return nil
}
