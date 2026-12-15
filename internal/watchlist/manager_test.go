package watchlist

import (
	"context"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

type memWatchlistStore struct {
	items map[string]storage.WatchlistItem
}

func (m *memWatchlistStore) AddToWatchlist(ctx context.Context, symbol, reason string, target, stopLoss float64) error {
	m.items[symbol] = storage.WatchlistItem{Symbol: symbol, AddedReason: reason, TargetPrice: target, StopLoss: stopLoss, IsActive: true}
	return nil
}

func (m *memWatchlistStore) RemoveFromWatchlist(ctx context.Context, symbol string) error {
	delete(m.items, symbol)
	return nil
}

func (m *memWatchlistStore) GetActiveWatchlist(ctx context.Context) ([]storage.WatchlistItem, error) {
	out := make([]storage.WatchlistItem, 0, len(m.items))
	for _, it := range m.items {
		out = append(out, it)
	}
	return out, nil
}

func TestWatchlistManagerAlertsAndAutoAdd(t *testing.T) {
	ctx := context.Background()
	wm := NewWatchlistManager(&memWatchlistStore{items: make(map[string]storage.WatchlistItem)}, zerolog.Nop())
	require.NoError(t, wm.Add(ctx, "RELIANCE", "breakout", 2900, 2750))
	require.NoError(t, wm.AutoAdd(ctx, "HDFCBANK", "OI > 2x avg"))

	items, err := wm.List(ctx)
	require.NoError(t, err)
	assert.Len(t, items, 2)

	alerts, err := wm.CheckAlerts(ctx, map[string]float64{"RELIANCE": 2920})
	require.NoError(t, err)
	require.Len(t, alerts, 1)
	assert.Equal(t, "TARGET_HIT", alerts[0].AlertType)

	require.NoError(t, wm.Remove(ctx, "HDFCBANK"))
	items2, _ := wm.List(ctx)
	assert.Len(t, items2, 1)
}
