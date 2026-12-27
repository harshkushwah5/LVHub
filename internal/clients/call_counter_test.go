package clients

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDailyCallCounterResetsByISTDay(t *testing.T) {
	var c dailyCallCounter
	d1 := time.Date(2026, 12, 27, 10, 0, 0, 0, istZone)
	d2 := time.Date(2026, 12, 28, 9, 0, 0, 0, istZone)

	c.inc(d1)
	c.inc(d1)
	assert.Equal(t, 2, c.countOn(d1))
	assert.Equal(t, 0, c.countOn(d2))

	c.inc(d2)
	assert.Equal(t, 1, c.countOn(d2))
	assert.Equal(t, 0, c.countOn(d1))
}

func TestTavilyAndOpenAICountCalls(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/search" {
			_, _ = w.Write([]byte(`{"results":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{}"}}]}`))
	}))
	defer srv.Close()

	tav := NewTavilyClient("test-key", srv.URL, srv.Client())
	oai := NewOpenAIClient("test-key", "gpt-4o-mini", srv.URL, srv.Client())
	now := time.Now()

	assert.Equal(t, 0, tav.CallsOn(now))
	assert.Equal(t, 0, oai.CallsOn(now))

	_, err := tav.NewsSearch(context.Background(), "NIFTY", 1)
	require.NoError(t, err)
	assert.Equal(t, 1, tav.CallsOn(now))

	_, err = oai.ChatCompletion(context.Background(), "sys", "usr")
	require.NoError(t, err)
	assert.Equal(t, 1, oai.CallsOn(now))
}
