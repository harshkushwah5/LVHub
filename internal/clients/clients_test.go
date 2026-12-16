package clients

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAllClientsWithHTTPMocks(t *testing.T) {
	ctx := context.Background()

	angelSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rest/auth/angelbroking/user/v1/loginByPassword":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": true, "data": map[string]any{"jwtToken": "jwt-1"}})
		case "/rest/secure/angelbroking/order/v1/getLtpData":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": true, "data": map[string]any{"ltp": 24500.0}})
		case "/rest/secure/angelbroking/market/v1/quote/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": true,
				"data":   map[string]any{"fetched": []map[string]any{{"symbolToken": "101", "strikePrice": 24500.0, "optionType": "CE", "opnInterest": 100000, "ltp": 120.0}}},
			})
		case "/rest/secure/angelbroking/historical/v1/getCandleData":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": true,
				"data":   [][]any{{"2026-12-15T09:15:00+05:30", 24400.0, 24520.0, 24380.0, 24500.0, 50000}},
			})
		}
	}))
	defer angelSrv.Close()

	angel := NewAngelClient("key", "C1", "1234", "JBSWY3DPEHPK3PXP", angelSrv.URL, angelSrv.Client())
	require.NoError(t, angel.Login(ctx))
	q, err := angel.GetQuote(ctx, "NSE", "NIFTY", "99926000")
	require.NoError(t, err)
	assert.Equal(t, 24500.0, q.LTP)
	chain, err := angel.GetOptionChain(ctx, "NIFTY", "2026-12-24", []string{"101"})
	require.NoError(t, err)
	require.Len(t, chain, 1)
	candles, err := angel.GetHistoricalCandles(ctx, "NSE", "NIFTY", "99926000", "ONE_DAY", time.Now().AddDate(0, 0, -5), time.Now())
	require.NoError(t, err)
	require.Len(t, candles, 1)

	tavSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{{"title": "NIFTY Rally", "url": "https://example.com/1", "content": "Up", "score": 0.9}},
		})
	}))
	defer tavSrv.Close()
	tav := NewTavilyClient("tv-key", tavSrv.URL, tavSrv.Client())
	res, err := tav.NewsSearch(ctx, "NSE", 1)
	require.NoError(t, err)
	require.Len(t, res, 1)

	oaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": `{"overall_sentiment": 0.7}`}}},
		})
	}))
	defer oaiSrv.Close()
	oai := NewOpenAIClient("oai-key", "gpt-4o-mini", oaiSrv.URL, oaiSrv.Client())
	var out struct {
		OverallSentiment float64 `json:"overall_sentiment"`
	}
	require.NoError(t, oai.ChatCompletionJSON(ctx, "sys", "usr", &out))
	assert.InDelta(t, 0.7, out.OverallSentiment, 0.001)

	tgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bottok/getUpdates" {
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": []map[string]any{{"update_id": 1}}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
	defer tgSrv.Close()
	tg := NewTelegramClient("tok", tgSrv.URL, tgSrv.Client())
	require.NoError(t, tg.SendMessageWithKeyboard(ctx, "123", "hi", [][]InlineButton{{{Text: "Status", CallbackData: "/status"}}}))
	upds, err := tg.GetUpdates(ctx, 0)
	require.NoError(t, err)
	require.Len(t, upds, 1)
}

func TestAngelHeadersIncluded(t *testing.T) {
	var capturedReq *http.Request
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedReq = r
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":true,"data":{"fetched":[{"ltp":24500}]}}`))
	}))
	defer ts.Close()

	client := NewAngelClient("test-api-key", "code", "mpin", "secret", ts.URL, ts.Client())
	client.jwtToken = "fake-jwt"

	_, err := client.GetQuote(context.Background(), "NSE", "Nifty 50", "99926000")
	require.NoError(t, err)
	require.NotNil(t, capturedReq)

	required := []string{
		"X-UserType", "X-SourceID", "X-ClientLocalIP",
		"X-ClientPublicIP", "X-MACAddress", "X-PrivateKey",
	}
	for _, h := range required {
		assert.NotEmpty(t, capturedReq.Header.Get(h), "missing required header: %s", h)
	}
	assert.Equal(t, "test-api-key", capturedReq.Header.Get("X-PrivateKey"))
	assert.Equal(t, "Bearer fake-jwt", capturedReq.Header.Get("Authorization"))
}

func TestYahooClientFallbackQuote(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.URL.Path, "/v8/finance/chart/")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"chart":{"result":[{"meta":{"regularMarketPrice":25680.5,"chartPreviousClose":25500.0}}]}}`))
	}))
	defer ts.Close()

	yc := NewYahooClient(ts.URL, ts.Client())
	q, err := yc.GetQuote(context.Background(), "Nifty 50", "99926000")
	require.NoError(t, err)
	assert.InDelta(t, 25680.5, q.LTP, 0.01)
	assert.InDelta(t, 25500.0, q.Close, 0.01)
}
