package watchlist

import (
	"context"
	"fmt"
	"strings"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

// Alert represents a price-level trigger for a watchlist symbol.
type Alert struct {
	Symbol      string  `json:"symbol"`
	AlertType   string  `json:"alert_type"` // TARGET_HIT or STOP_LOSS_HIT
	Price       float64 `json:"price"`
	Level       float64 `json:"level"`
	Description string  `json:"description"`
}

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

// AutoAdd adds a symbol when Options Chain Agent detects unusual OI buildup (>2x average).
func (wm *WatchlistManager) AutoAdd(ctx context.Context, symbol, reason string) error {
	return wm.Add(ctx, symbol, "AUTO_OI: "+reason, 0, 0)
}

// CheckAlerts checks if any active watchlist symbol hit target_price or stop_loss.
func (wm *WatchlistManager) CheckAlerts(ctx context.Context, quotes map[string]float64) ([]Alert, error) {
	items, err := wm.List(ctx)
	if err != nil {
		return nil, err
	}
	var alerts []Alert
	for _, it := range items {
		px, ok := quotes[strings.ToUpper(it.Symbol)]
		if !ok || px <= 0 {
			continue
		}
		if it.TargetPrice > 0 && px >= it.TargetPrice {
			alerts = append(alerts, Alert{
				Symbol:      it.Symbol,
				AlertType:   "TARGET_HIT",
				Price:       px,
				Level:       it.TargetPrice,
				Description: fmt.Sprintf("%s reached target %.2f (ltp=%.2f)", it.Symbol, it.TargetPrice, px),
			})
		}
		if it.StopLoss > 0 && px <= it.StopLoss {
			alerts = append(alerts, Alert{
				Symbol:      it.Symbol,
				AlertType:   "STOP_LOSS_HIT",
				Price:       px,
				Level:       it.StopLoss,
				Description: fmt.Sprintf("%s hit stop loss %.2f (ltp=%.2f)", it.Symbol, it.StopLoss, px),
			})
		}
	}
	return alerts, nil
}
