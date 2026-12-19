package reports

import (
	"bytes"
	"context"
	"encoding/csv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/agents"
	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// cycleRows builds one cycle's snapshot rows the way the options agent does.
func cycleRows(expiry, at time.Time, quotes []clients.OptionQuote) []storage.OptionsSnapshotRow {
	var out []storage.OptionsSnapshotRow
	for _, q := range quotes {
		r := agents.BuildOptionsSnapshot("NIFTY", expiry, q, 65)
		r.CapturedAt = at
		out = append(out, r)
	}
	return out
}

func TestTwoConsecutiveCyclesJoinOnExpiryStrikeType(t *testing.T) {
	expiry := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	c1 := time.Date(2026, 12, 21, 4, 0, 0, 0, time.UTC)
	c2 := c1.Add(5 * time.Minute)
	prev := cycleRows(expiry, c1, []clients.OptionQuote{
		{Strike: 24000, OptionType: "CE", OI: 1000, LTP: 120},
		{Strike: 24000, OptionType: "PE", OI: 900, LTP: 95},
		{Strike: 24100, OptionType: "CE", OI: 700, LTP: 80}, // drops out of the chain in cycle 2
	})
	cur := cycleRows(expiry, c2, []clients.OptionQuote{
		{Strike: 24000, OptionType: "CE", OI: 1100, LTP: 118},
		{Strike: 24000, OptionType: "PE", OI: 950, LTP: 99},
		{Strike: 23900, OptionType: "PE", OI: 600, LTP: 70}, // new in cycle 2
	})
	// Same strike and type but another expiry never joins.
	cur = append(cur, cycleRows(expiry.AddDate(0, 0, 7), c2, []clients.OptionQuote{{Strike: 24000, OptionType: "CE", OI: 5}})...)

	pairs := JoinCycles(prev, cur)
	require.Len(t, pairs, 2)
	for _, p := range pairs {
		assert.Equal(t, KeyOf(p.Prev), KeyOf(p.Cur))
		assert.Equal(t, c1, p.Prev.CapturedAt)
		assert.Equal(t, c2, p.Cur.CapturedAt)
	}
	assert.Equal(t, OptionKey{Expiry: "2026-12-22", Strike: 24000, OptionType: "CE"}, pairs[0].Key)
	assert.Equal(t, 100, pairs[0].Cur.OI-pairs[0].Prev.OI)
	assert.Equal(t, 50, pairs[1].Cur.OI-pairs[1].Prev.OI)
}

func TestWriteOptionsCSVKeepsOriginalColumnsFirst(t *testing.T) {
	var buf bytes.Buffer
	rows := cycleRows(time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 21, 4, 0, 0, 0, time.UTC),
		[]clients.OptionQuote{{Strike: 24000, OptionType: "CE", OI: 1000, LTP: 120, Bid: 119, Ask: 121, Token: "123"}})
	require.NoError(t, WriteOptionsCSV(rows, &buf))
	recs, err := csv.NewReader(&buf).ReadAll()
	require.NoError(t, err)
	require.Len(t, recs, 2)
	assert.Equal(t, []string{"id", "symbol", "expiry", "strike", "option_type", "oi", "volume", "iv", "ltp", "captured_at"}, recs[0][:10])
	assert.Equal(t, "2026-12-22", recs[1][2])
	assert.Equal(t, "65", recs[1][14])
	assert.Equal(t, "123", recs[1][15])

	n, err := ExportOptionsSnapshots(context.Background(), nil, "NIFTY", time.Time{}, time.Time{}, &buf)
	assert.NoError(t, err)
	assert.Equal(t, 0, n)
}
