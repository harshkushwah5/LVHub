package composer

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
)

type mockTelegramSender struct {
	sent []string
}

func (m *mockTelegramSender) SendMessage(_ context.Context, _, text string) error {
	m.sent = append(m.sent, text)
	return nil
}

func TestRollbackMonitorConsecutiveLossesAndReset(t *testing.T) {
	ctx := context.Background()
	st := newMockAutoStore()
	tg := &mockTelegramSender{}

	spec := baseSpec(t, "AND", mustRaw(t, Rule{Indicator: "pcr_oi", Operator: "gt", Value: 1.0}))
	raw, _ := json.Marshal(spec)
	id, _ := st.InsertGeneratedStrategy(ctx, "live_strat", "", raw, nil, "manual")
	_ = st.UpdateStrategyStatus(ctx, id, "live", "")

	rb := NewRollbackMonitor(st, tg, "12345", 3, zerolog.Nop())

	// 2 losses then a win -> resets streak, remains live
	rb.OnTradeClosed(ctx, id, -100)
	rb.OnTradeClosed(ctx, id, -100)
	rb.OnTradeClosed(ctx, id, 250)
	s, _ := st.GetStrategyByID(ctx, id)
	assert.Equal(t, "live", s.Status)
	assert.Empty(t, tg.sent)

	// 3 consecutive losses -> auto-reverted to paper + Telegram alert
	rb.OnTradeClosed(ctx, id, -100)
	rb.OnTradeClosed(ctx, id, -100)
	rb.OnTradeClosed(ctx, id, -100)
	s2, _ := st.GetStrategyByID(ctx, id)
	assert.Equal(t, "paper", s2.Status)
	assert.Len(t, tg.sent, 1)
}
