package manager

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

func TestConsensusOptionType(t *testing.T) {
	assert.Equal(t, "CE", consensusOptionType("bullish"))
	assert.Equal(t, "PE", consensusOptionType("Bearish"))
	assert.Equal(t, "", consensusOptionType("neutral"))
}

func TestUsableOptionsSignal(t *testing.T) {
	now := time.Date(2026, 12, 21, 5, 0, 0, 0, time.UTC) // 10:30 IST Monday
	fresh := storage.OptionsSignal{Direction: "CE", Premium: 30, CreatedAt: now.Add(-5 * time.Minute),
		Expiry: time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)}

	_, ok := usableOptionsSignal(fresh, "CE", now, false)
	assert.True(t, ok, "fresh matching signal is usable")

	stale := fresh
	stale.CreatedAt = now.Add(-2 * time.Hour)
	_, ok = usableOptionsSignal(stale, "CE", now, false)
	assert.False(t, ok, "signals older than 30m must not price a trade")

	_, ok = usableOptionsSignal(fresh, "PE", now, false)
	assert.False(t, ok, "a CE signal must never price a bearish (PE) trade")

	expired := fresh
	expired.Expiry = time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)
	_, ok = usableOptionsSignal(expired, "CE", now, false)
	assert.False(t, ok, "expired contract is unusable")

	wait := fresh
	wait.Direction = "WAIT"
	_, ok = usableOptionsSignal(wait, "CE", now, false)
	assert.False(t, ok)
	_, ok = usableOptionsSignal(wait, "CE", now, true)
	assert.True(t, ok, "WAIT allowed only for fallback ATM pricing")

	unknownExp := fresh
	unknownExp.Expiry = time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)
	got, ok := usableOptionsSignal(unknownExp, "CE", now, false)
	assert.True(t, ok)
	assert.True(t, got.Expiry.IsZero(), "NULL expiry (1970) is cleared, not sent to LVTrade")

	unpriced := fresh
	unpriced.Premium = 0
	_, ok = usableOptionsSignal(unpriced, "CE", now, false)
	assert.False(t, ok)
}

func TestActivePaperPositionsWithoutTrader(t *testing.T) {
	m := &ResearchManager{}
	assert.Equal(t, 0, m.activePaperPositions())
}
