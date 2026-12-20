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
