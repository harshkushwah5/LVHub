package clients

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// scripServer serves a minimal Angel scrip master. lotsize is a string, as in the real file.
func scripServer(t *testing.T, hits *int32) *httptest.Server {
	t.Helper()
	ist := time.FixedZone("IST", 5*3600+30*60)
	near := time.Now().In(ist).AddDate(0, 0, 3)
	far := near.AddDate(0, 1, 0)
	past := time.Now().In(ist).AddDate(0, 0, -7)
	exp := func(d time.Time) string { return strings.ToUpper(d.Format("02Jan2006")) }
	rows := []map[string]string{
		// An expired contract with an old lot size must be ignored.
		{"token": "1", "symbol": "NIFTYOLD24000CE", "name": "NIFTY", "expiry": exp(past), "strike": "2400000", "lotsize": "75", "instrumenttype": "OPTIDX", "exch_seg": "NFO"},
		{"token": "2", "symbol": "NIFTYNEAR24000CE", "name": "NIFTY", "expiry": exp(near), "strike": "2400000", "lotsize": "65", "instrumenttype": "OPTIDX", "exch_seg": "NFO"},
		{"token": "3", "symbol": "NIFTYNEAR24000PE", "name": "NIFTY", "expiry": exp(near), "strike": "2400000", "lotsize": "65", "instrumenttype": "OPTIDX", "exch_seg": "NFO"},
		{"token": "4", "symbol": "NIFTYFAR24000CE", "name": "NIFTY", "expiry": exp(far), "strike": "2400000", "lotsize": "70", "instrumenttype": "OPTIDX", "exch_seg": "NFO"},
		{"token": "5", "symbol": "BANKNIFTYNEAR55000CE", "name": "BANKNIFTY", "expiry": exp(near), "strike": "5500000", "lotsize": "30", "instrumenttype": "OPTIDX", "exch_seg": "NFO"},
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(hits, 1)
		_ = json.NewEncoder(w).Encode(rows)
	}))
}

// c. Lot sizes come from the scrip master (nearest unexpired contract); a cache without lot sizes is reloaded.
func TestNFOMasterLotSize(t *testing.T) {
	var hits int32
	srv := scripServer(t, &hits)
	defer srv.Close()

	cases := []struct {
		name      string
		seedCache bool
		symbol    string
		want      int
		wantHits  int32
	}{
		{"NIFTY from master", false, "NIFTY", 65, 1},
		{"BANKNIFTY from master", false, "BANKNIFTY", 30, 1},
		{"unknown symbol", false, "FINNIFTY", 0, 1},
		{"stale cache without lot sizes is reloaded", true, "NIFTY", 65, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			atomic.StoreInt32(&hits, 0)
			cache := filepath.Join(t.TempDir(), "nfo.json")
			if tc.seedCache {
				// Cache written by the old code: fresh mtime, no lot_size field.
				old := `[{"token":"9","symbol":"NIFTYX24000CE","name":"NIFTY","expiry":"2099-01-01","strike":24000,"option_type":"CE"}]`
				require.NoError(t, os.WriteFile(cache, []byte(old), 0o644))
			}
			m := NewNFOMaster(cache)
			m.url = srv.URL
			assert.Equal(t, tc.want, m.LotSize(t.Context(), tc.symbol))
			assert.Equal(t, tc.wantHits, atomic.LoadInt32(&hits))

			// The reloaded cache now carries lot sizes and is reused without another download.
			m2 := NewNFOMaster(cache)
			m2.url = srv.URL
			assert.Equal(t, tc.want, m2.LotSize(t.Context(), tc.symbol))
			assert.Equal(t, tc.wantHits, atomic.LoadInt32(&hits), fmt.Sprintf("cache reused for %s", tc.symbol))
		})
	}
}
