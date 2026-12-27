package reports

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/clients"
)

func TestDailyReportIncludesPaidAPICallCounts(t *testing.T) {
	var sentText string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Text string `json:"text"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		sentText = body.Text
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	tg := clients.NewTelegramClient("dummy", srv.URL, srv.Client())
	gen := NewDailyGenerator(nil, tg, "12345", zerolog.Nop())
	gen.SetPaidAPICounts(func(date time.Time) (int, int) {
		return 11, 7
	})

	_, err := gen.Generate(context.Background(), time.Date(2026, 12, 27, 15, 45, 0, 0, time.UTC))
	require.NoError(t, err)
	assert.Contains(t, sentText, "\nPaid API calls: Tavily=11, OpenAI=7")
}
