package watchlist

import (
	"context"
	"strings"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

// WatchlistStore abstracts PostgreSQL watchlist operations.
type WatchlistStore interface {
	AddToWatchlist(ctx context.Context, symbol, reason string, target, stopLoss float64) error
	RemoveFromWatchlist(ctx context.Context, symbol string) error
	GetActiveWatchlist(ctx context.Context) ([]storage.WatchlistItem, error)
}

// WatchlistManager manages tracked symbols, unusual-OI auto-adds, and price alerts.
type WatchlistManager struct {
	store WatchlistStore
	log   zerolog.Logger
}

// NewWatchlistManager constructs a WatchlistManager.
func NewWatchlistManager(store WatchlistStore, log zerolog.Logger) *WatchlistManager {
	return &WatchlistManager{store: store, log: log}
}

// Add adds or updates a symbol in the watchlist.
func (wm *WatchlistManager) Add(ctx context.Context, symbol, reason string, target, stopLoss float64) error {
	return wm.store.AddToWatchlist(ctx, strings.ToUpper(strings.TrimSpace(symbol)), reason, target, stopLoss)
}

// Remove deactivates a symbol from the watchlist.
func (wm *WatchlistManager) Remove(ctx context.Context, symbol string) error {
	return wm.store.RemoveFromWatchlist(ctx, strings.ToUpper(strings.TrimSpace(symbol)))
}

// List returns active watchlist entries.
func (wm *WatchlistManager) List(ctx context.Context) ([]storage.WatchlistItem, error) {
	return wm.store.GetActiveWatchlist(ctx)
}
