package ops

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

type recSender struct {
	mu   sync.Mutex
	msgs []string
	err  error
}

func (r *recSender) SendMessage(_ context.Context, _, text string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.msgs = append(r.msgs, text)
	return r.err
}

func (r *recSender) all() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.msgs...)
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time      { return c.t }
func (c *clock) add(d time.Duration) { c.t = c.t.Add(d) }
func istTime(h, m int) time.Time     { return time.Date(2026, 12, 21, h, m, 0, 0, IST()) } // a Monday
func newTestMonitor(s Sender, c *clock) *Monitor {
	m := NewMonitor(s, "chat", StaticInfo{ConsensusMode: "equal", RiskLimitsText: "x"}, c.now)
	m.SetSynchronous()
	return m
}

func TestStartupMessageCarriesBuildBridgeModeAndLimits(t *testing.T) {
	s := &recSender{}
	c := &clock{t: istTime(8, 55)}
	m := NewMonitor(s, "chat", StaticInfo{BridgeEnabled: false, ConsensusMode: "equal",
		RiskLimitsText: RiskLimitsText(15000, 6500, 3, 750, 2000, 3)}, c.now)
	m.SetSynchronous()
	m.Startup()
	require.Len(t, s.all(), 1)
	msg := s.all()[0]
	for _, want := range []string{"Build dev", "bridge: disabled", "Consensus mode: equal", "per position 6500", "risk per trade 750"} {
		assert.Contains(t, msg, want)
	}
}

func TestFirstCycleOncePerDayAndHealth(t *testing.T) {
	s := &recSender{}
	c := &clock{t: istTime(9, 10)}
	m := newTestMonitor(s, c)

	h := m.Health(true)
	assert.Equal(t, "healthy", h["status"]) // market not open yet
	assert.Equal(t, false, h["market_open"])
	assert.Nil(t, h["last_cycle_at"])

	c.t = istTime(9, 15)
	m.CycleCompleted(nil)
	c.add(5 * time.Minute)
	m.CycleCompleted(errors.New("kill switch active: x"))
	msgs := s.all()
	require.Len(t, msgs, 1)
	assert.Contains(t, msgs[0], "first research cycle")

	h = m.Health(false)
	assert.Equal(t, "healthy", h["status"])
	assert.Equal(t, true, h["market_open"])
	assert.Equal(t, 2, h["cycles_today"])
	assert.Equal(t, "kill switch active: x", h["last_cycle_error"])
	assert.Equal(t, int64(0), h["last_cycle_age_seconds"])
	assert.Equal(t, false, h["postgres_ok"])
	assert.Equal(t, "equal", h["consensus_mode"])

	// Next day: cycles_today resets and the first-cycle message is sent again.
	c.t = time.Date(2026, 12, 22, 9, 16, 0, 0, IST())
	assert.Equal(t, 0, m.Health(true)["cycles_today"])
	m.CycleCompleted(nil)
	assert.Len(t, s.all(), 2)
}

func TestStallAlertOncePerIncidentAndRecovery(t *testing.T) {
	s := &recSender{}
	c := &clock{t: istTime(9, 0)} // process started before the open
	m := newTestMonitor(s, c)

	c.t = istTime(9, 26) // 11 minutes after the open, no cycle yet
	m.Check()
	assert.Empty(t, s.all())
	assert.Equal(t, "healthy", m.Health(true)["status"])

	c.t = istTime(9, 27) // 12 minutes
	m.Check()
	m.Check() // once per incident
	c.add(3 * time.Minute)
	m.Check()
	msgs := s.all()
	require.Len(t, msgs, 1)
	assert.Contains(t, msgs[0], "STALLED")
	assert.Equal(t, "degraded", m.Health(true)["status"])

	m.CycleCompleted(nil)
	msgs = s.all()
	require.Len(t, msgs, 3) // first cycle of the day + recovery
	assert.True(t, strings.Contains(msgs[2], "recovered"))
	assert.Equal(t, "healthy", m.Health(true)["status"])

	// A second incident after a completed cycle alerts again.
	c.add(12 * time.Minute)
	m.Check()
	assert.Len(t, s.all(), 4)

	// Market closed: never degraded, no alert.
	c.t = istTime(16, 30)
	m.Check()
	assert.Len(t, s.all(), 4)
	assert.Equal(t, "healthy", m.Health(true)["status"])
}

func TestAgentFailureAlertAfterThreeFreshFailuresOncePerDay(t *testing.T) {
	s := &recSender{}
	c := &clock{t: istTime(9, 20)}
	m := newTestMonitor(s, c)

	m.AgentRun("news_sentiment", errors.New("tavily 500"))
	m.AgentRun("news_sentiment", errors.New("tavily 500"))
	m.AgentRun("news_sentiment", nil) // a success resets the count
	m.AgentRun("news_sentiment", errors.New("tavily 500"))
	m.AgentRun("news_sentiment", errors.New("tavily 500"))
	assert.Empty(t, s.all())
	m.AgentRun("news_sentiment", errors.New("tavily 503"))
	m.AgentRun("news_sentiment", errors.New("tavily 503"))
	msgs := s.all()
	require.Len(t, msgs, 1)
	assert.Contains(t, msgs[0], "news_sentiment")
	assert.Contains(t, msgs[0], "tavily 503")

	// Same day: no second alert even after a recovery and three new failures.
	m.AgentRun("news_sentiment", nil)
	for i := 0; i < 3; i++ {
		m.AgentRun("news_sentiment", errors.New("again"))
	}
	assert.Len(t, s.all(), 1)

	h := m.Health(true)["agents"].(map[string]any)["news_sentiment"].(map[string]any)
	assert.Equal(t, "again", h["last_error"])
	assert.NotNil(t, h["last_success_at"])

	// Next day it can alert again.
	c.t = time.Date(2026, 12, 22, 9, 20, 0, 0, IST())
	m.AgentRun("news_sentiment", errors.New("x"))
	assert.Len(t, s.all(), 2)
}

func TestTelegramFailureNeverBlocksOrPanics(t *testing.T) {
	s := &recSender{err: errors.New("telegram unreachable")}
	c := &clock{t: istTime(9, 15)}
	m := newTestMonitor(s, c)
	m.CycleCompleted(nil) // send fails, logged only
	assert.Equal(t, 1, m.Health(true)["cycles_today"])

	// Default dispatch is asynchronous: a sender that never returns does not hold the caller.
	block := make(chan struct{})
	slow := NewMonitor(blockingSender{block}, "chat", StaticInfo{}, c.now)
	done := make(chan struct{})
	go func() { slow.CycleCompleted(nil); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("CycleCompleted blocked on Telegram")
	}
	close(block)

	// No sender at all (Telegram off) is fine.
	off := NewMonitor(nil, "", StaticInfo{}, c.now)
	off.CycleCompleted(nil)
	off.Check()
}

type blockingSender struct{ ch chan struct{} }

func (b blockingSender) SendMessage(ctx context.Context, _, _ string) error {
	select {
	case <-b.ch:
	case <-ctx.Done():
	}
	return nil
}

type recRecorder struct {
	mu  sync.Mutex
	evs []storage.OpsEvent
}

func (r *recRecorder) InsertOpsEvent(_ context.Context, ev storage.OpsEvent) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.evs = append(r.evs, ev)
	return nil
}

func (r *recRecorder) kinds() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, e := range r.evs {
		out = append(out, e.Kind+"/"+e.Event+"/"+e.Subject)
	}
	return out
}

func TestIncidentsStartsAndBridgeModeAreRecorded(t *testing.T) {
	c := &clock{t: istTime(9, 0)}
	m := newTestMonitor(&recSender{}, c)
	rec := &recRecorder{}
	m.SetRecorder(rec)

	m.Startup()
	c.t = istTime(9, 30)
	m.Check() // stall opens
	m.Check() // once per incident
	m.CycleCompleted(nil)
	for i := 0; i < 4; i++ {
		m.AgentRun("news_sentiment", errors.New("x"))
	}
	m.AgentRun("news_sentiment", nil)
	m.BridgeMode(true, true)

	assert.Equal(t, []string{
		"start/start/", "stall/open/", "stall/close/",
		"agent_failure/open/news_sentiment", "agent_failure/close/news_sentiment", "bridge_mode/change/",
	}, rec.kinds())
	assert.Equal(t, false, rec.evs[0].Details["bridge_enabled"])
	assert.Equal(t, true, rec.evs[5].Details["bridge_dry_run"])
	assert.Equal(t, true, m.Health(true)["bridge_enabled"])
}
