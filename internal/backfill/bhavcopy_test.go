package backfill

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func buildTestBhavcopyZip(t *testing.T) []byte {
	t.Helper()
	csvContent := "INSTRUMENT,SYMBOL,EXPIRY_DT,STRIKE_PR,OPTION_TYP,OPEN,HIGH,LOW,CLOSE,SETTLE_PR,CONTRACTS,VAL_INLAKH,OPEN_INT,CHG_IN_OI,TIMESTAMP\n" +
		"OPTIDX,NIFTY,24-Dec-2026,24500,CE,110,130,100,120,120,5000,1000,250000,10000,14-Dec-2026\n" +
		"OPTIDX,BANKNIFTY,24-Dec-2026,52000,PE,200,220,180,210,210,3000,900,150000,-5000,14-Dec-2026\n" +
		"OPTSTK,RELIANCE,24-Dec-2026,1300,CE,25,30,20,28,28,100,50,10000,100,14-Dec-2026\n" +
		"FUTIDX,NIFTY,24-Dec-2026,0,XX,24500,24600,24400,24550,24550,2000,500,100000,1000,14-Dec-2026\n"

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("fo14DEC2026bhav.csv")
	require.NoError(t, err)
	_, err = w.Write([]byte(csvContent))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func TestBhavcopyURLParseFilterAndRunner(t *testing.T) {
	d := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	assert.Equal(t,
		"https://archives.nseindia.com/content/historical/DERIVATIVES/2026/DEC/fo15DEC2026bhav.csv.zip",
		bhavcopyURL(d),
	)

	zipBytes := buildTestBhavcopyZip(t)
	rows, err := parseBhavcopyZip(bytes.NewReader(zipBytes))
	require.NoError(t, err)
	require.Len(t, rows, 4)

	filtered := filterIndexOptions(rows)
	require.Len(t, filtered, 2)
	assert.Equal(t, "NIFTY", filtered[0].Symbol)
	assert.Equal(t, "CE", filtered[0].OptionType)
	assert.Equal(t, "BANKNIFTY", filtered[1].Symbol)
	assert.Equal(t, "PE", filtered[1].OptionType)

	// Test BhavcopyRunner against mock httptest server
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(zipBytes)
	}))
	defer srv.Close()

	st := newMockBackfillStore()
	runner := NewBhavcopyRunner(srv.Client(), st, zerolog.Nop())
	runner.dayPause = 0
	runner.urlFn = func(_ time.Time) string { return srv.URL }

	mon := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	fetched, stored, _, err := runner.Run(context.Background(), Job{
		ID: 1, JobType: "bhavcopy", PeriodStart: mon, PeriodEnd: mon,
	})
	require.NoError(t, err)
	assert.Equal(t, 2, fetched)
	assert.Equal(t, 2, stored)
	assert.Len(t, st.optEOD, 2)
}
