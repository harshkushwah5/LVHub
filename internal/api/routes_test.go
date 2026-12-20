package api

import (
	"flag"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var updateRoutes = flag.Bool("update-routes", false, "rewrite testdata/routes.golden from the current server")

// The server's routes (method and path) are part of its contract with the dashboard, LVTrade and
// the watchdog: this test fails on any added, removed or renamed route.
func TestRouteListMatchesGolden(t *testing.T) {
	app := NewServer(nil)
	seen := map[string]bool{}
	for _, r := range app.GetRoutes(true) {
		if r.Method == "HEAD" || r.Method == "USE" {
			continue // fiber adds HEAD for every GET; USE is middleware, not a route
		}
		seen[r.Method+" "+r.Path] = true
	}
	lines := make([]string, 0, len(seen))
	for l := range seen {
		lines = append(lines, l)
	}
	sort.Strings(lines)
	got := strings.Join(lines, "\n") + "\n"
	path := filepath.Join("testdata", "routes.golden")
	if *updateRoutes {
		require.NoError(t, os.MkdirAll("testdata", 0o755))
		require.NoError(t, os.WriteFile(path, []byte(got), 0o644))
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, strings.ReplaceAll(string(want), "\r\n", "\n"), got)
}
