package riskfreeze

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var shipped = Limits{MaxCapital: 15000, MaxPerPosition: 6500, MaxPositions: 3, MaxRiskPerTrade: 750, DailyLossLimit: 2000, MaxConcurrentPositions: 3}

func paths(t *testing.T) (string, string) {
	d := t.TempDir()
	return filepath.Join(d, "config", "frozen_risk.json"), filepath.Join(d, "docs", "risk_changes.jsonl")
}

func logLines(t *testing.T, p string) []Change {
	f, err := os.Open(p)
	require.NoError(t, err)
	defer f.Close()
	var out []Change
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var c Change
		require.NoError(t, json.Unmarshal(sc.Bytes(), &c))
		out = append(out, c)
	}
	return out
}

func TestCompareEachLimit(t *testing.T) {
	looser, other := Compare(shipped, shipped)
	assert.Empty(t, looser)
	assert.Empty(t, other)

	e := shipped
	e.MaxConcurrentPositions = 4
	e.DailyLossLimit = 1500
	looser, other = Compare(e, shipped)
	require.Len(t, looser, 1)
	assert.Equal(t, "paper_trading.max_concurrent_positions", looser[0].Name)
	require.Len(t, other, 1)
	assert.Equal(t, "daily_loss_limit", other[0].Name)

	for _, mut := range []func(*Limits){
		func(l *Limits) { l.MaxCapital++ }, func(l *Limits) { l.MaxPerPosition++ }, func(l *Limits) { l.MaxPositions++ },
		func(l *Limits) { l.MaxRiskPerTrade++ }, func(l *Limits) { l.DailyLossLimit++ }, func(l *Limits) { l.MaxConcurrentPositions++ },
	} {
		e := shipped
		mut(&e)
		looser, _ := Compare(e, shipped)
		assert.Len(t, looser, 1, "every one of the six limits refuses start when raised")
	}
}

func TestFreezeAndCheck(t *testing.T) {
	fp, lp := paths(t)
	now := time.Date(2026, 12, 20, 3, 30, 0, 0, time.UTC)

	_, err := Check(fp, shipped, "equal")
	assert.True(t, errors.Is(err, ErrNotFrozen))

	_, err = Freeze(fp, lp, shipped, "equal", "", "b", false, now)
	assert.Error(t, err, "a reason is required")

	_, err = Freeze(fp, lp, shipped, "equal", "initial freeze 2026-12-20", "b", false, now)
	require.NoError(t, err)
	v, err := Check(fp, shipped, "equal")
	require.NoError(t, err)
	assert.False(t, v.Refuse())
	assert.Equal(t, "initial freeze 2026-12-20", v.Frozen.Reason)

	// Looser at start: refused.
	loose := shipped
	loose.MaxRiskPerTrade = 1000
	v, err = Check(fp, loose, "equal")
	require.NoError(t, err)
	assert.True(t, v.Refuse())

	// Tighter at start: starts, with a difference to warn about.
	tight := shipped
	tight.MaxCapital = 10000
	v, _ = Check(fp, tight, "equal")
	assert.False(t, v.Refuse())
	assert.Len(t, v.Other, 1)

	// Freezing a looser value needs the flag; without it nothing is written.
	_, err = Freeze(fp, lp, loose, "equal", "raise risk", "b", false, now)
	assert.Error(t, err)
	assert.Len(t, logLines(t, lp), 1)
	ch, err := Freeze(fp, lp, loose, "equal", "raise risk", "b", true, now.Add(time.Hour))
	require.NoError(t, err)
	assert.Len(t, ch.Looser, 1)
	v, _ = Check(fp, loose, "equal")
	assert.False(t, v.Refuse())

	// A tighter freeze needs no flag. The log only grows.
	_, err = Freeze(fp, lp, tight, "equal", "lower capital", "b", false, now.Add(2*time.Hour))
	require.NoError(t, err)
	lines := logLines(t, lp)
	require.Len(t, lines, 3)
	assert.Nil(t, lines[0].Previous)
	assert.Equal(t, 1000.0, lines[2].Previous.MaxRiskPerTrade)
}

func TestConsensusModeIsFrozenWithTheLimits(t *testing.T) {
	fp, lp := paths(t)
	now := time.Date(2026, 12, 20, 3, 30, 0, 0, time.UTC)
	_, err := Freeze(fp, lp, shipped, "", "initial freeze 2026-12-20", "b", false, now)
	require.NoError(t, err)
	f, _ := Load(fp)
	assert.Equal(t, "equal", f.ConsensusMode)

	// Switching to scored in config.yaml alone refuses to start.
	v, err := Check(fp, shipped, "scored")
	require.NoError(t, err)
	assert.True(t, v.ModeChanged)
	assert.True(t, v.Refuse())

	// Recording the switch needs --allow-looser-risk and lands in the log.
	_, err = Freeze(fp, lp, shipped, "scored", "switch to scored", "b", false, now)
	assert.Error(t, err)
	ch, err := Freeze(fp, lp, shipped, "scored", "switch to scored", "b", true, now)
	require.NoError(t, err)
	assert.Equal(t, "equal", ch.PreviousMode)
	assert.Equal(t, "scored", ch.NewMode)
	v, _ = Check(fp, shipped, "scored")
	assert.False(t, v.Refuse())

	// Going back to equal also has to be recorded, but needs no flag.
	v, _ = Check(fp, shipped, "")
	assert.True(t, v.Refuse())
	_, err = Freeze(fp, lp, shipped, "equal", "back to equal", "b", false, now)
	require.NoError(t, err)
	assert.Len(t, logLines(t, lp), 3)

	_, err = Freeze(fp, lp, shipped, "weighted", "typo", "b", true, now)
	assert.Error(t, err)
}
