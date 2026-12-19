// Package ops makes LVHub visible from outside: the build version, a real /api/health, and
// Telegram messages at start, on the first cycle of the day, on a stalled research loop and on an
// agent that keeps failing. Nothing here may block or change a research cycle: every send runs
// off the cycle's goroutine and a failed send is only logged.
package ops

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
)

// Version and BuildTime are set at build time by scripts/build.ps1:
//
//	-ldflags "-X github.com/harshkushwah5/LVHub/internal/ops.Version=<git short hash> -X ...BuildTime=<UTC time>"
var (
	Version   = "dev"
	BuildTime = ""
)

// Build returns "<version> (<build time>)", or just the version when the time is unknown.
func Build() string {
	if BuildTime == "" {
		return Version
	}
	return Version + " (" + BuildTime + ")"
}

// StallAfter is how long the market may be open without a completed research cycle before
// LVHub reports itself degraded and alerts. Cycles run every 5 minutes.
const StallAfter = 12 * time.Minute

// AgentFailureAlertAfter is the number of fresh runs in a row an agent may fail before one alert.
const AgentFailureAlertAfter = 3

// Sender is the part of the Telegram client the monitor uses.
type Sender interface {
	SendMessage(ctx context.Context, chatID, text string) error
}

var ist = func() *time.Location {
	if loc, err := time.LoadLocation("Asia/Kolkata"); err == nil && loc != nil {
		return loc
	}
	return time.FixedZone("IST", 5*3600+30*60)
}()

// IST returns the India time zone.
func IST() *time.Location { return ist }

// MarketOpen reports NSE cash-market hours, Mon-Fri 09:15-15:30 IST. Exchange holidays are not
// known here.
func MarketOpen(t time.Time) bool {
	loc := t.In(ist)
	if loc.Weekday() < time.Monday || loc.Weekday() > time.Friday {
		return false
	}
	mins := loc.Hour()*60 + loc.Minute()
	return mins >= 9*60+15 && mins <= 15*60+30
}

func marketOpenAt(t time.Time) time.Time {
	loc := t.In(ist)
	return time.Date(loc.Year(), loc.Month(), loc.Day(), 9, 15, 0, 0, ist)
}

// StaticInfo is what the health report and the start message carry besides live state.
type StaticInfo struct {
	BridgeEnabled  bool
	BridgeDryRun   bool
	ConsensusMode  string
	RiskLimitsText string
}

type agentState struct {
	lastSuccess  time.Time
	lastError    string
	lastErrorAt  time.Time
	failsInARow  int
	alertedOnDay string
}

// Monitor tracks the research loop and sends the operational Telegram messages.
type Monitor struct {
	mu      sync.Mutex
	now     func() time.Time
	sender  Sender
	chatID  string
	info    StaticInfo
	started time.Time

	// dispatch runs a send. Default: on its own goroutine with a timeout, so a slow or
	// unreachable Telegram never holds up a cycle. Tests make it synchronous.
	dispatch func(func())

	lastCycleAt    time.Time
	lastCycleError string
	cyclesToday    int
	cycleDay       string
	firstCycleSent string
	stalled        bool
	agents         map[string]*agentState
}

// NewMonitor builds a Monitor. sender may be nil (Telegram off).
func NewMonitor(sender Sender, chatID string, info StaticInfo, now func() time.Time) *Monitor {
	if now == nil {
		now = time.Now
	}
	return &Monitor{
		now:      now,
		sender:   sender,
		chatID:   chatID,
		info:     info,
		started:  now(),
		dispatch: func(f func()) { go f() },
		agents:   map[string]*agentState{},
	}
}

// SetSynchronous makes every send run inline (tests).
func (m *Monitor) SetSynchronous() { m.dispatch = func(f func()) { f() } }

// SetConsensusMode updates the consensus mode shown in health.
func (m *Monitor) SetConsensusMode(mode string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.info.ConsensusMode = mode
}

func (m *Monitor) send(text string) {
	if m.sender == nil || m.chatID == "" {
		return
	}
	sender, chat := m.sender, m.chatID
	m.dispatch(func() {
		defer func() {
			if r := recover(); r != nil {
				log.Warn().Interface("panic", r).Msg("ops telegram send panicked")
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := sender.SendMessage(ctx, chat, text); err != nil {
			log.Warn().Err(err).Msg("ops telegram send failed")
		}
	})
}

// Startup sends the one message at start: build, bridge state, consensus mode, risk limits.
func (m *Monitor) Startup() {
	m.mu.Lock()
	info := m.info
	m.mu.Unlock()
	bridge := "disabled"
	if info.BridgeEnabled {
		bridge = "ENABLED"
		if info.BridgeDryRun {
			bridge = "enabled, dry run"
		}
	}
	m.send(fmt.Sprintf("LVHub started. Build %s. LVTrade bridge: %s. Consensus mode: %s. Risk limits: %s.",
		Build(), bridge, info.ConsensusMode, info.RiskLimitsText))
}

// AgentRun records one agent's fresh run. A reused report is not a run and is not recorded.
func (m *Monitor) AgentRun(name string, err error) {
	now := m.now()
	m.mu.Lock()
	st := m.agents[name]
	if st == nil {
		st = &agentState{}
		m.agents[name] = st
	}
	var alert string
	if err == nil {
		st.lastSuccess = now
		st.failsInARow = 0
	} else {
		st.lastError = err.Error()
		st.lastErrorAt = now
		st.failsInARow++
		day := now.In(ist).Format("2006-01-02")
		if st.failsInARow >= AgentFailureAlertAfter && st.alertedOnDay != day {
			st.alertedOnDay = day
			alert = fmt.Sprintf("LVHub agent %s failed %d fresh runs in a row. Last error: %s", name, st.failsInARow, err.Error())
		}
	}
	m.mu.Unlock()
	if alert != "" {
		m.send(alert)
	}
}

// CycleCompleted records a finished research cycle (err is what RunCycle returned).
func (m *Monitor) CycleCompleted(err error) {
	now := m.now()
	day := now.In(ist).Format("2006-01-02")
	var msgs []string
	m.mu.Lock()
	m.lastCycleAt = now
	m.lastCycleError = ""
	if err != nil {
		m.lastCycleError = err.Error()
	}
	if m.cycleDay != day {
		m.cycleDay = day
		m.cyclesToday = 0
	}
	m.cyclesToday++
	if m.firstCycleSent != day {
		m.firstCycleSent = day
		msgs = append(msgs, fmt.Sprintf("LVHub: first research cycle of %s completed at %s IST.", day, now.In(ist).Format("15:04")))
	}
	if m.stalled {
		m.stalled = false
		msgs = append(msgs, fmt.Sprintf("LVHub research loop recovered: cycle completed at %s IST.", now.In(ist).Format("15:04")))
	}
	m.mu.Unlock()
	for _, s := range msgs {
		m.send(s)
	}
}

// stallAgeLocked is how long the loop has gone without a completed cycle while the market was
// open, counted from the later of the last cycle, the start of the process and today's open.
func (m *Monitor) stallAgeLocked(now time.Time) time.Duration {
	since := m.lastCycleAt
	if m.started.After(since) {
		since = m.started
	}
	if open := marketOpenAt(now); open.After(since) {
		since = open
	}
	return now.Sub(since)
}

// Check raises a stall alert once per incident: market open and no cycle completed for StallAfter.
func (m *Monitor) Check() {
	now := m.now()
	m.mu.Lock()
	var alert string
	if MarketOpen(now) && !m.stalled {
		if age := m.stallAgeLocked(now); age >= StallAfter {
			m.stalled = true
			last := "none today"
			if !m.lastCycleAt.IsZero() {
				last = m.lastCycleAt.In(ist).Format("2006-01-02 15:04 IST")
			}
			alert = fmt.Sprintf("LVHub research loop STALLED: no cycle completed for %d minutes while the market is open (last cycle: %s).", int(age.Minutes()), last)
		}
	}
	m.mu.Unlock()
	if alert != "" {
		m.send(alert)
	}
}

// Health is the /api/health body. postgresOK comes from the caller's ping.
func (m *Monitor) Health(postgresOK bool) map[string]any {
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	open := MarketOpen(now)
	status := "healthy"
	if open && m.stallAgeLocked(now) >= StallAfter {
		status = "degraded"
	}
	var lastCycle any
	var lastAge any
	if !m.lastCycleAt.IsZero() {
		lastCycle = m.lastCycleAt.UTC().Format(time.RFC3339)
		lastAge = int64(now.Sub(m.lastCycleAt).Seconds())
	}
	cycles := m.cyclesToday
	if m.cycleDay != now.In(ist).Format("2006-01-02") {
		cycles = 0
	}
	names := make([]string, 0, len(m.agents))
	for n := range m.agents {
		names = append(names, n)
	}
	sort.Strings(names)
	agents := map[string]any{}
	for _, n := range names {
		st := m.agents[n]
		a := map[string]any{"last_success_at": nil, "last_error": nil, "last_error_at": nil, "failures_in_a_row": st.failsInARow}
		if !st.lastSuccess.IsZero() {
			a["last_success_at"] = st.lastSuccess.UTC().Format(time.RFC3339)
		}
		if st.lastError != "" {
			a["last_error"] = st.lastError
			a["last_error_at"] = st.lastErrorAt.UTC().Format(time.RFC3339)
		}
		agents[n] = a
	}
	var lastErr any
	if m.lastCycleError != "" {
		lastErr = m.lastCycleError
	}
	return map[string]any{
		"status":                 status,
		"build":                  Build(),
		"started_at":             m.started.UTC().Format(time.RFC3339),
		"market_open":            open,
		"last_cycle_at":          lastCycle,
		"last_cycle_age_seconds": lastAge,
		"cycles_today":           cycles,
		"last_cycle_error":       lastErr,
		"agents":                 agents,
		"postgres_ok":            postgresOK,
		"bridge_enabled":         m.info.BridgeEnabled,
		"bridge_dry_run":         m.info.BridgeDryRun,
		"consensus_mode":         m.info.ConsensusMode,
	}
}

// RiskLimitsText formats limits for the start message.
func RiskLimitsText(maxCapital, maxPerPosition float64, maxPositions int, maxRiskPerTrade, dailyLossLimit float64, maxComposer int) string {
	parts := []string{
		fmt.Sprintf("capital %.0f", maxCapital),
		fmt.Sprintf("per position %.0f", maxPerPosition),
		fmt.Sprintf("positions %d", maxPositions),
		fmt.Sprintf("risk per trade %.0f", maxRiskPerTrade),
		fmt.Sprintf("daily loss %.0f", dailyLossLimit),
		fmt.Sprintf("composer positions %d", maxComposer),
	}
	return strings.Join(parts, ", ")
}
