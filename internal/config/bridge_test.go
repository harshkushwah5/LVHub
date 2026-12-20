package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBridgeCeiling(t *testing.T) {
	cases := []struct {
		name                       string
		envOn, envDry              bool
		enabledSet, yamlOn         bool
		dryRunSet, yamlDry         bool
		wantOn, wantDry, wantNoted bool
	}{
		{"yaml off caps env on", true, false, true, false, true, true, false, true, true},
		{"yaml dry caps env live", true, false, true, true, true, true, true, true, true},
		{"both allow live", true, false, true, true, true, false, true, false, false},
		{"env off stays off even if yaml on", false, true, true, true, true, false, false, true, false},
		{"no yaml section: env decides", true, false, false, false, false, false, true, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := &Config{LVTradeBridgeEnabled: c.envOn, LVTradeBridgeDryRun: c.envDry}
			applyBridgeCeiling(cfg, c.enabledSet, c.yamlOn, c.dryRunSet, c.yamlDry)
			assert.Equal(t, c.wantOn, cfg.LVTradeBridgeEnabled)
			assert.Equal(t, c.wantDry, cfg.LVTradeBridgeDryRun)
			assert.Equal(t, c.wantNoted, cfg.LVTradeBridgeCapped != "")
		})
	}
}

// End to end through Load: an environment that enables the live bridge is held off by config.yaml.
func TestLoadKeepsBridgeOffWhenConfigYamlSaysSo(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(cfgPath, []byte("lvtrade_bridge:\n  enabled: false\n  dry_run: true\n"), 0o644))
	wd, _ := os.Getwd()
	require.NoError(t, os.Chdir(dir)) // no .env in the temp dir
	defer func() { _ = os.Chdir(wd) }()
	t.Setenv("LVTRADE_BRIDGE_ENABLED", "true")
	t.Setenv("LVTRADE_BRIDGE_DRY_RUN", "false")
	cfg, err := Load(cfgPath)
	require.NoError(t, err)
	assert.False(t, cfg.LVTradeBridgeEnabled)
	assert.True(t, cfg.LVTradeBridgeDryRun)
	assert.NotEmpty(t, cfg.LVTradeBridgeCapped)
}
