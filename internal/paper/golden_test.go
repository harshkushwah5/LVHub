package paper

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var updateGolden = flag.Bool("update-golden", false, "rewrite testdata/*.golden from the current code")

// checkGolden compares v, as indented JSON, with testdata/<name>.golden.
func checkGolden(t *testing.T, name string, v any) {
	t.Helper()
	got, err := json.MarshalIndent(v, "", "  ")
	require.NoError(t, err)
	got = append(got, '\n')
	path := filepath.Join("testdata", name+".golden")
	if *updateGolden {
		require.NoError(t, os.MkdirAll("testdata", 0o755))
		require.NoError(t, os.WriteFile(path, got, 0o644))
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err, "run go test -run %s -update-golden once to create it", t.Name())
	assert.Equal(t, strings.ReplaceAll(string(want), "\r\n", "\n"), string(got))
}

// CheckEntry for one lot under fixed limits and inputs.
func TestGoldenCheckEntry(t *testing.T) {
	l := Limits{MaxPerPosition: 6500, MaxRiskPerTrade: 750, MaxConsensus: 3, MaxComposer: 2}
	type in struct {
		Kill          bool
		Premium, Stop float64
		Lot           int
	}
	cases := map[string]in{
		"allowed":            {false, 80, 70, 75},
		"kill_switch":        {true, 80, 70, 75},
		"lot_unknown":        {false, 80, 70, 0},
		"no_premium":         {false, 0, 0, 75},
		"stop_above_premium": {false, 80, 85, 75},
		"risk_over_limit":    {false, 80, 56, 75},
		"position_over_cap":  {false, 90, 85, 75},
	}
	out := map[string]string{}
	for name, c := range cases {
		out[name] = CheckEntry(l, c.Kill, "daily loss", c.Premium, c.Stop, c.Lot)
	}
	out["limits_unset"] = CheckEntry(Limits{}, false, "", 80, 70, 75)
	checkGolden(t, "check_entry", out)
}
