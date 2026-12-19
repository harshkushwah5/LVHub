// Package riskfreeze pins LVHub's risk limits to a frozen copy, the way LVTrade freezes its rules.
// The frozen values live in config/frozen_risk.json; every freeze is appended to
// docs/risk_changes.jsonl and never rewritten. At start the effective limits (after environment
// overrides) are compared with the frozen ones: a looser limit refuses to start.
package riskfreeze

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Default paths, relative to the working directory LVHub runs in (the repository root).
const (
	DefaultFrozenPath = "config/frozen_risk.json"
	DefaultLogPath    = "docs/risk_changes.jsonl"
)

// Limits are the frozen risk values. For every one of them, higher is looser.
type Limits struct {
	MaxCapital             float64 `json:"max_capital"`
	MaxPerPosition         float64 `json:"max_per_position"`
	MaxPositions           int     `json:"max_positions"`
	MaxRiskPerTrade        float64 `json:"max_risk_per_trade"`
	DailyLossLimit         float64 `json:"daily_loss_limit"`
	MaxConcurrentPositions int     `json:"paper_trading.max_concurrent_positions"`
}

// Frozen is the content of config/frozen_risk.json.
type Frozen struct {
	Limits Limits `json:"limits"`
	Date   string `json:"date"`
	Reason string `json:"reason"`
	Build  string `json:"build,omitempty"`
}

// Change is one line of docs/risk_changes.jsonl.
type Change struct {
	At          string  `json:"at"`
	Reason      string  `json:"reason"`
	Build       string  `json:"build,omitempty"`
	Previous    *Limits `json:"previous"`
	New         Limits  `json:"new"`
	Looser      []Diff  `json:"looser,omitempty"`
	AllowLooser bool    `json:"allow_looser_risk"`
}

// Diff is one limit that differs between effective and frozen.
type Diff struct {
	Name      string  `json:"name"`
	Frozen    float64 `json:"frozen"`
	Effective float64 `json:"effective"`
}

func (d Diff) String() string {
	return fmt.Sprintf("%s %g (frozen %g)", d.Name, d.Effective, d.Frozen)
}

func (l Limits) fields() []Diff {
	return []Diff{
		{Name: "max_capital", Effective: l.MaxCapital},
		{Name: "max_per_position", Effective: l.MaxPerPosition},
		{Name: "max_positions", Effective: float64(l.MaxPositions)},
		{Name: "max_risk_per_trade", Effective: l.MaxRiskPerTrade},
		{Name: "daily_loss_limit", Effective: l.DailyLossLimit},
		{Name: "paper_trading.max_concurrent_positions", Effective: float64(l.MaxConcurrentPositions)},
	}
}

// Compare splits the differences between effective and frozen into looser (an effective value
// higher than frozen) and other (lower, so tighter).
func Compare(effective, frozen Limits) (looser, other []Diff) {
	e, f := effective.fields(), frozen.fields()
	for i := range e {
		d := Diff{Name: e[i].Name, Frozen: f[i].Effective, Effective: e[i].Effective}
		switch {
		case d.Effective > d.Frozen:
			looser = append(looser, d)
		case d.Effective < d.Frozen:
			other = append(other, d)
		}
	}
	return looser, other
}

// ErrNotFrozen means config/frozen_risk.json does not exist yet.
var ErrNotFrozen = errors.New("risk limits are not frozen yet")

// Load reads the frozen file.
func Load(path string) (*Frozen, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFrozen
	}
	if err != nil {
		return nil, err
	}
	var f Frozen
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return &f, nil
}

// Command is the command that freezes the current limits, printed when start is refused.
const Command = `bin\lvhub.exe freeze-risk --reason "<why the limits changed>" --allow-looser-risk`

// Verdict is the result of the start-up check.
type Verdict struct {
	Frozen *Frozen
	Looser []Diff
	Other  []Diff
}

// Refuse reports whether LVHub must not start.
func (v Verdict) Refuse() bool { return len(v.Looser) > 0 }

// Check compares the effective limits with the frozen file.
func Check(path string, effective Limits) (Verdict, error) {
	f, err := Load(path)
	if err != nil {
		return Verdict{}, err
	}
	looser, other := Compare(effective, f.Limits)
	return Verdict{Frozen: f, Looser: looser, Other: other}, nil
}

// Freeze writes effective as the new frozen limits and appends the change to the log. A looser
// value than the current freeze needs allowLooser.
func Freeze(frozenPath, logPath string, effective Limits, reason, build string, allowLooser bool, now time.Time) (Change, error) {
	if reason == "" {
		return Change{}, errors.New("--reason is required")
	}
	var previous *Limits
	var looser []Diff
	cur, err := Load(frozenPath)
	switch {
	case err == nil:
		previous = &cur.Limits
		looser, _ = Compare(effective, cur.Limits)
		if len(looser) > 0 && !allowLooser {
			return Change{}, fmt.Errorf("looser than the current freeze (%v): pass --allow-looser-risk to accept", looser)
		}
	case !errors.Is(err, ErrNotFrozen):
		return Change{}, err
	}
	at := now.UTC().Format(time.RFC3339)
	ch := Change{At: at, Reason: reason, Build: build, Previous: previous, New: effective, Looser: looser, AllowLooser: allowLooser}

	// Append to the log first: a freeze without its log line must never exist.
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return Change{}, err
	}
	line, _ := json.Marshal(ch)
	lf, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return Change{}, err
	}
	if _, err := lf.Write(append(line, '\n')); err != nil {
		_ = lf.Close()
		return Change{}, err
	}
	if err := lf.Close(); err != nil {
		return Change{}, err
	}

	if err := os.MkdirAll(filepath.Dir(frozenPath), 0o755); err != nil {
		return Change{}, err
	}
	out, _ := json.MarshalIndent(Frozen{Limits: effective, Date: at, Reason: reason, Build: build}, "", "  ")
	tmp := frozenPath + ".tmp"
	if err := os.WriteFile(tmp, append(out, '\n'), 0o644); err != nil {
		return Change{}, err
	}
	return ch, os.Rename(tmp, frozenPath)
}
