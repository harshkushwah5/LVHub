package manager

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
	"golang.org/x/sync/errgroup"

	"github.com/harshkushwah5/LVHub/internal/agents"
	"github.com/harshkushwah5/LVHub/internal/bridge"
	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/composer"
	"github.com/harshkushwah5/LVHub/internal/entry"
	"github.com/harshkushwah5/LVHub/internal/eventbus"
	"github.com/harshkushwah5/LVHub/internal/gate"
	"github.com/harshkushwah5/LVHub/internal/paper"
	"github.com/harshkushwah5/LVHub/internal/risk"
	"github.com/harshkushwah5/LVHub/internal/scorecard"
	"github.com/harshkushwah5/LVHub/internal/storage"
	"github.com/harshkushwah5/LVHub/internal/timeframe"
)

// ConsensusResult holds the merged output of a research cycle.
type ConsensusResult struct {
	Reports          []*agents.AgentReport `json:"reports"`
	Signals          []agents.Signal       `json:"signals"`
	ConsensusReached bool                  `json:"consensus_reached"`
	Direction        string                `json:"direction"`
	AvgConfidence    float64               `json:"avg_confidence"`
	AgreeCount       int                   `json:"agree_count"`
	GateDecision     *gate.GateDecision    `json:"gate_decision,omitempty"`
	Timestamp        time.Time             `json:"timestamp"`
}

// ResearchManager runs all 4 agents concurrently via errgroup, builds consensus, gates, and notifies.
type ResearchManager struct {
	agents               []agents.Agent
	store                *storage.Store
	gate                 *gate.ReleaseGate
	bridge               *bridge.LVTradeBridge
	telegram             *clients.TelegramClient
	chatID               string
	bus                  *eventbus.EventBus
	riskMgr              *risk.Manager
	smartEntry           *entry.SmartEntry
	mtf                  *timeframe.MTFAnalyzer
	paperTrader          *paper.Trader
	lvTradeBridgeEnabled bool
	composer             *composer.Composer
	stateBuilder         *composer.StateBuilder
	costGuard            *composer.CostGuard

	// Agent cadence: an agent with a minimum interval runs fresh at most once per interval;
	// in between, its last report is reused for consensus (marked Reused, with its age).
	cadenceMu     sync.Mutex
	agentObserver func(name string, err error)
	ledger        *scorecard.Ledger
	shadow        *shadowRecorder
	consensusMode string
	weights       *weightSource
	minInterval   map[string]time.Duration
	lastFresh     map[string]*agents.AgentReport
	lastFreshAt   map[string]time.Time
	now           func() time.Time
}

// SetAgentIntervals sets the minimum interval between fresh runs per agent name.
func (m *ResearchManager) SetAgentIntervals(intervals map[string]time.Duration) {
	m.cadenceMu.Lock()
	defer m.cadenceMu.Unlock()
	m.minInterval = make(map[string]time.Duration, len(intervals))
	for k, v := range intervals {
		m.minInterval[k] = v
	}
}

// SetConsensus sets consensus.mode ("equal" or "scored") and the scorecard the scored consensus
// reads its weights from. In equal mode the scored decision is only computed and recorded (shadow);
// in scored mode it replaces the equal-vote consensus.
func (m *ResearchManager) SetConsensus(mode string, store scorecard.Store) {
	m.consensusMode = mode
	if store != nil {
		m.weights = &weightSource{store: store, days: 90, refreshEvery: 30 * time.Minute}
	}
}

// AttachLedger attaches the agent scorecard ledger: every cycle writes its fresh predictions and
// scores matured ones. Failures there are logged and the cycle continues.
func (m *ResearchManager) AttachLedger(l *scorecard.Ledger) { m.ledger = l }

// SetAgentObserver is told about every fresh agent run (err nil on success). It must not block.
func (m *ResearchManager) SetAgentObserver(f func(name string, err error)) { m.agentObserver = f }

func (m *ResearchManager) observeAgent(name string, err error) {
	if m.agentObserver == nil {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			log.Warn().Interface("panic", r).Str("agent", name).Msg("agent observer panicked")
		}
	}()
	m.agentObserver(name, err)
}

// SetClock replaces the manager's clock (tests).
func (m *ResearchManager) SetClock(now func() time.Time) { m.now = now }

func (m *ResearchManager) clock() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

// reusableReport returns a copy of the agent's last fresh report, marked reused with its age, when
// the agent's minimum interval has not passed since that report. Otherwise nil: run it fresh.
func (m *ResearchManager) reusableReport(name string, now time.Time) *agents.AgentReport {
	m.cadenceMu.Lock()
	defer m.cadenceMu.Unlock()
	iv := m.minInterval[name]
	last, ok := m.lastFresh[name]
	if iv <= 0 || !ok || last == nil {
		return nil
	}
	age := now.Sub(m.lastFreshAt[name])
	if age >= iv {
		return nil
	}
	cp := *last
	cp.Reused = true
	cp.AgeSeconds = math.Round(age.Seconds())
	return &cp
}

func (m *ResearchManager) rememberFresh(name string, rep *agents.AgentReport, at time.Time) {
	m.cadenceMu.Lock()
	defer m.cadenceMu.Unlock()
	if m.lastFresh == nil {
		m.lastFresh = map[string]*agents.AgentReport{}
		m.lastFreshAt = map[string]time.Time{}
	}
	m.lastFresh[name] = rep
	m.lastFreshAt[name] = at
}

// AttachMTF attaches MTFAnalyzer so RunCycle includes multi-timeframe confluence in consensus.
func (m *ResearchManager) AttachMTF(mtf *timeframe.MTFAnalyzer) {
	m.mtf = mtf
}

// AttachPaperTrader attaches the internal paper Trader to ResearchManager.
func (m *ResearchManager) AttachPaperTrader(t *paper.Trader) {
	m.paperTrader = t
}

// AttachComposer attaches the Strategy Composer and MarketState builder to ResearchManager.
func (m *ResearchManager) AttachComposer(c *composer.Composer, sb *composer.StateBuilder) {
	m.composer = c
	m.stateBuilder = sb
}

// AttachCostGuard attaches a CostGuard to wrap composer evaluations.
func (m *ResearchManager) AttachCostGuard(cg *composer.CostGuard) {
	m.costGuard = cg
}

// SetLVTradeBridgeEnabled toggles forwarding approved signals to external LVTrade.
func (m *ResearchManager) SetLVTradeBridgeEnabled(enabled bool) {
	m.lvTradeBridgeEnabled = enabled
}

// AttachBusRiskAndEntry gives the research manager the event bus, the risk manager and the smart-entry check.
func (m *ResearchManager) AttachBusRiskAndEntry(bus *eventbus.EventBus, rm *risk.Manager, se *entry.SmartEntry) {
	m.bus = bus
	m.riskMgr = rm
	m.smartEntry = se
}

// NewResearchManager constructs a ResearchManager.
func NewResearchManager(
	agentList []agents.Agent,
	store *storage.Store,
	releaseGate *gate.ReleaseGate,
	br *bridge.LVTradeBridge,
	tg *clients.TelegramClient,
	chatID string,
) *ResearchManager {
	return &ResearchManager{
		agents:               agentList,
		store:                store,
		gate:                 releaseGate,
		bridge:               br,
		telegram:             tg,
		chatID:               chatID,
		lvTradeBridgeEnabled: true,
	}
}

// EvaluateConsensus finds the majority direction among the agents that vote (bullish or bearish;
// strategy_tester and any neutral report do not vote). Consensus needs at least 3 agents in that
// direction and a mean confidence >= 0.6, where the mean is over those agreeing agents only.
// Both numbers are heuristics, not a validated edge; the scorecard is what measures the agents.
func EvaluateConsensus(reports []*agents.AgentReport) ConsensusResult {
	res := ConsensusResult{Reports: reports, Direction: "neutral", Timestamp: time.Now().UTC()}
	count := map[string]int{}
	confSum := map[string]float64{}

	for _, r := range reports {
		if r == nil {
			continue
		}
		res.Signals = append(res.Signals, r.Signals...)
		if len(r.Signals) == 0 {
			continue
		}
		d := r.Signals[0].Direction
		if d == "bullish" || d == "bearish" {
			count[d]++
			confSum[d] += r.Confidence
		}
	}

	bestDir := "neutral"
	switch {
	case count["bullish"] > count["bearish"]:
		bestDir = "bullish"
	case count["bearish"] > count["bullish"]:
		bestDir = "bearish"
	}
	if bestDir == "neutral" {
		// No majority (no votes, or a tie): nothing to agree on.
		res.AgreeCount = count["bullish"]
		return res
	}
	res.Direction = bestDir
	res.AgreeCount = count[bestDir]
	res.AvgConfidence = math.Round((confSum[bestDir]/float64(count[bestDir]))*1000) / 1000
	if res.AgreeCount >= 3 && res.AvgConfidence >= 0.6 {
		res.ConsensusReached = true
	}
	return res
}

// RunCycle runs all agents concurrently (individual errors do not abort other agents).
func (m *ResearchManager) RunCycle(ctx context.Context) (ConsensusResult, error) {
	if m.riskMgr != nil {
		active, reason, killErr := m.riskMgr.CheckKillSwitch(ctx)
		if killErr != nil {
			log.Warn().Err(killErr).Msg("check kill switch failed")
		}
		if active {
			return ConsensusResult{Direction: "neutral", Timestamp: time.Now().UTC()}, fmt.Errorf("kill switch active: %s", reason)
		}
	}

	g, gctx := errgroup.WithContext(ctx)
	var mu sync.Mutex
	reports := make([]*agents.AgentReport, 0, len(m.agents))

	cycleAt := m.clock()
	for _, ag := range m.agents {
		agent := ag
		if reused := m.reusableReport(agent.Name(), cycleAt); reused != nil {
			// Reused for consensus only: nothing is stored again for it.
			reports = append(reports, reused)
			continue
		}
		g.Go(func() error {
			rep, err := agent.Run(gctx)
			if err != nil {
				log.Warn().Err(err).Str("agent", agent.Name()).Msg("agent run failed")
				m.observeAgent(agent.Name(), err)
				return nil // one failure must not fail the cycle
			}
			if rep == nil {
				log.Warn().Str("agent", agent.Name()).Msg("agent returned nil report")
				m.observeAgent(agent.Name(), fmt.Errorf("agent returned no report"))
				return nil
			}
			m.observeAgent(agent.Name(), nil)
			m.rememberFresh(agent.Name(), rep, cycleAt)
			mu.Lock()
			reports = append(reports, rep)
			mu.Unlock()
			return nil
		})
	}
	_ = g.Wait() // every agent goroutine returns nil: failures are recorded per agent above

	cons := EvaluateConsensus(reports)

	var mtfForLedger *timeframe.MTFResult
	if m.mtf != nil {
		if mtfRes, mtfErr := m.mtf.Analyze(ctx, "NIFTY", clients.AngelSymbolTokens["NIFTY"]); mtfErr == nil {
			mtfCopy := mtfRes
			mtfForLedger = &mtfCopy
			if mtfRes.Direction != "neutral" {
				if mtfRes.Direction == cons.Direction {
					cons.AgreeCount++
					cons.AvgConfidence = math.Round(((cons.AvgConfidence+mtfRes.Confluence)/2.0)*1000) / 1000
				} else if cons.AgreeCount >= 3 {
					cons.ConsensusReached = false
				}
			}
		}
	}

	var scoredRows []storage.AgentPrediction
	if m.weights != nil {
		wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		scored := ScoreConsensus(cycleDirections(reports, mtfForLedger), m.weights.get(wctx, m.clock()))
		cancel()
		if m.consensusMode == ConsensusModeScored {
			cons = scored.asConsensus(cons)
		}
		if scored.Reached {
			scoredRows = append(scoredRows, scoredRow(cycleAt, scored, reports))
		}
	}

	if m.ledger != nil {
		m.ledger.Record(ctx, append(buildCycleRows(cycleAt, reports, mtfForLedger, cons), scoredRows...))
		m.ledger.ScoreMatured(ctx, m.clock())
	}
	if m.shadow != nil {
		m.shadow.recordCycle(ctx, cycleAt, cycleSpots(reports)["NIFTY"], m.ledger)
	}

	if m.store != nil {
		if _, err := m.store.InsertReport(ctx, "research_manager", "consensus", "NIFTY", map[string]any{
			"consensus_reached": cons.ConsensusReached,
			"direction":         cons.Direction,
			"agree_count":       cons.AgreeCount,
			"avg_confidence":    cons.AvgConfidence,
			"agent_count":       len(reports),
		}, cons.AvgConfidence); err != nil {
			log.Warn().Err(err).Msg("insert report failed")
		}
	}

	if m.composer != nil && m.stateBuilder != nil {
		if state, stErr := m.stateBuilder.BuildFor(ctx, "NIFTY"); stErr == nil {
			var fired []composer.FiredSignal
			if m.costGuard != nil {
				var firedErr error
				fired, firedErr = m.costGuard.Wrap(ctx, func() ([]composer.FiredSignal, error) {
					return m.composer.EvaluateAll(ctx, state)
				})
				if firedErr != nil {
					log.Warn().Err(firedErr).Msg("composer evaluation failed")
				}
			} else {
				var firedErr error
				fired, firedErr = m.composer.EvaluateAll(ctx, state)
				if firedErr != nil {
					log.Warn().Err(firedErr).Msg("composer evaluation failed")
				}
			}
			for _, fs := range fired {
				cons.Signals = append(cons.Signals, agents.Signal{
					Type:      "composer:" + fs.Spec.Name,
					Symbol:    state.Symbol,
					Direction: fs.Result.Direction,
					Strength:  fs.Result.Confidence,
				})
				if fs.Status == "paper" {
					// Paper strategies only open paper positions, never bridge to LVTrade.
					if m.paperTrader != nil {
						optType := fs.Spec.Action.OptionType
						if optType == "" {
							if fs.Result.Direction == "bullish" {
								optType = "CE"
							} else {
								optType = "PE"
							}
						}
						slPct := fs.Spec.Risk.StopLossPct / 100.0
						if slPct <= 0 {
							slPct = 0.30
						}
						premium, strike, expiry, lotSize, priced := m.resolveOptionPricing(ctx, state.Symbol, optType, time.Now())
						if !priced {
							log.Warn().Str("strategy", fs.Spec.Name).Msg("composer paper entry skipped: no fresh options_signal premium")
							continue
						}
						if _, err := m.paperTrader.Open(ctx, storage.OptionsSignal{
							Symbol:     state.Symbol,
							Direction:  optType,
							Confidence: fs.Result.Confidence * 100,
							Strike:     strike,
							Expiry:     expiry,
							Premium:    premium,
							LotSize:    lotSize,
							StopLoss:   math.Round(premium*(1.0-slPct)*100) / 100,
							Reason:     "composer:" + fs.Spec.Name,
							Context:    map[string]any{"strategy_id": fs.StrategyID, "strategy_name": fs.Spec.Name},
						}, "composer:"+fs.Spec.Name); err != nil {
							log.Warn().Err(err).Str("strategy", fs.Spec.Name).Msg("composer paper entry rejected")
						}
					}
				} else if fs.Status == "live" && fs.Result.Direction == cons.Direction {
					cons.AgreeCount++
				}
			}
		}
	}

	if cons.ConsensusReached && m.gate != nil {
		if m.bus != nil {
			if err := m.bus.Publish(ctx, eventbus.NewSignalFiredEvent("NIFTY", cons.Direction, cons.AvgConfidence)); err != nil {
				log.Warn().Err(err).Msg("publish signal fired event failed")
			}
		}
		liveSpot := m.resolveLiveSpot(ctx, "NIFTY", reports)
		if m.smartEntry != nil {
			ec := m.smartEntry.Check(ctx, entry.EntryCandidate{
				Symbol:        "NIFTY",
				Direction:     cons.Direction,
				LTP:           liveSpot,
				MTFConfluence: cons.AvgConfidence,
			})
			if !ec.Passed {
				return cons, nil
			}
		}
		now := time.Now()
		optType := consensusOptionType(cons.Direction)
		// Only a fresh, unexpired options signal of the SAME option type may price the candidate.
		var recentOptSig *storage.OptionsSignal
		if m.store != nil {
			if sigs, err := m.store.GetRecentOptionsSignals(ctx, "NIFTY", 1); err == nil && len(sigs) > 0 {
				if sig, ok := usableOptionsSignal(sigs[0], optType, now, false); ok {
					recentOptSig = &sig
				}
			}
		}
		var dailyLoss float64
		if m.store != nil {
			if pnl, err := m.store.GetDailyPnL(ctx); err == nil && pnl < 0 {
				dailyLoss = math.Abs(pnl)
			}
		}
		// The gate candidate is an OPTION trade: its entry price must be an option premium,
		// never the index spot (spot ~25,000 x 25 lots = Rs 6L position -> gate rejects every cycle).
		var fbPremium, fbStrike float64
		var fbExpiry time.Time
		var fbLot int
		priced := recentOptSig != nil
		if recentOptSig == nil {
			fbPremium, fbStrike, fbExpiry, fbLot, priced = m.resolveOptionPricing(ctx, "NIFTY", optType, now)
			if !priced {
				log.Warn().Str("direction", cons.Direction).Msg("consensus candidate using fallback premium; no fresh options_signal available")
			}
		}
		cand := buildConsensusCandidate(cons.Direction, cons.AvgConfidence, recentOptSig, fbPremium, fbLot)
		dec := m.gate.Evaluate(cand, dailyLoss, m.activePaperPositions())
		cons.GateDecision = &dec
		if !dec.Approved {
			log.Info().Strs("reasons", dec.Reasons).Str("direction", cons.Direction).Msg("consensus candidate rejected by gate")
		}
		if dec.Approved && !priced {
			// A placeholder premium is not a tradable price: no paper entry, nothing sent to LVTrade.
			log.Warn().Str("direction", cons.Direction).Msg("gate approved a fallback-priced candidate; skipping paper entry and bridge")
		}
		if dec.Approved && priced {
			// Paper position opens only AFTER the gate approves, at the gate-approved price.
			paperPositionID := 0
			if m.paperTrader != nil && recentOptSig != nil {
				if pid, err := m.paperTrader.Open(ctx, *recentOptSig, paper.SourceConsensus); err == nil {
					paperPositionID = pid
				} else {
					log.Warn().Err(err).Msg("paper entry rejected after gate approval")
				}
			}
			if m.bridge != nil && m.lvTradeBridgeEnabled {
				req := buildOutboundRequest(dec.Candidate, cons.Direction, recentOptSig, fbStrike, fbExpiry, paperPositionID)
				if id, err := m.bridge.SendCandidate(ctx, req); err != nil {
					log.Error().Err(err).Int("lvhub_signal_id", id).Str("direction", cons.Direction).Msg("lvtrade bridge send failed")
				}
			}
		}
	}

	if m.telegram != nil && m.chatID != "" {
		msg := fmt.Sprintf("LVHub Cycle: direction=%s, agree=%d, conf=%.2f, consensus=%v",
			cons.Direction, cons.AgreeCount, cons.AvgConfidence, cons.ConsensusReached)
		// Off the cycle's path: a slow or unreachable Telegram must not hold up the next cycle.
		tg, chat := m.telegram, m.chatID
		go func() {
			sctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if err := tg.SendMessage(sctx, chat, msg); err != nil {
				log.Warn().Err(err).Msg("cycle telegram message failed")
			}
		}()
	}

	return cons, nil
}

// Fallback option premium used only when no options_signal has been stored yet. The lot size
// comes from clients.FallbackLotSize, the one place that knows lot sizes.
const defaultFallbackPremium = 100.0

// buildOutboundRequest maps an approved gate candidate to the request sent to LVTrade.
// The option type comes from the options signal (CE/PE) when available, else from the consensus direction.
// Strike/expiry are only attached when they belong to the same option type, so LVTrade never shadows a wrong contract.
func buildOutboundRequest(c gate.SignalCandidate, consDirection string, sig *storage.OptionsSignal, fbStrike float64, fbExpiry time.Time, paperPositionID int) bridge.OutboundRequest {
	optType := ""
	switch strings.ToLower(consDirection) {
	case "bullish":
		optType = "CE"
	case "bearish":
		optType = "PE"
	}
	req := bridge.OutboundRequest{
		SourcePaperPositionID: paperPositionID,
		Symbol:                c.Symbol,
		Direction:             c.Direction,
		Strategy:              c.Strategy,
		OptionType:            optType,
		EntryPrice:            c.EntryPrice,
		StopLoss:              c.StopLoss,
		Target:                c.Target,
		Lots:                  1,
		Confidence:            c.Confidence,
	}
	if sig != nil && sig.Premium > 0 && (sig.Direction == "CE" || sig.Direction == "PE") {
		req.SourceOptionsSignalID = sig.ID
		if optType == "" || optType == sig.Direction {
			req.OptionType = sig.Direction
			req.Strike = sig.Strike
			req.Expiry = sig.Expiry
		}
	} else if fbStrike > 0 {
		req.Strike = fbStrike
		req.Expiry = fbExpiry
	}
	return req
}

// buildConsensusCandidate constructs the risk-gate candidate for a consensus signal.
// Pricing priority: the most recent options signal's premium/lot size, else the supplied
// fallback premium/lot (from resolveOptionPricing). Index spot is never used as entry price.
func buildConsensusCandidate(direction string, confidence float64, sig *storage.OptionsSignal, fbPremium float64, fbLot int) gate.SignalCandidate {
	entryPx := fbPremium
	qty := fbLot
	slPx := 0.0
	if sig != nil && sig.Premium > 0 {
		entryPx = sig.Premium
		slPx = sig.StopLoss
		if sig.LotSize > 0 {
			qty = sig.LotSize
		}
	}
	if entryPx <= 0 {
		entryPx = defaultFallbackPremium
	}
	if qty <= 0 {
		qty = clients.FallbackLotSize("NIFTY")
	}
	if slPx <= 0 || slPx >= entryPx {
		slPx = math.Round(entryPx*0.7*100) / 100
	}
	targetPx := math.Round(entryPx*1.4*100) / 100
	return gate.SignalCandidate{
		Symbol:       "NIFTY",
		Direction:    direction,
		Strategy:     "consensus",
		EntryPrice:   entryPx,
		StopLoss:     slPx,
		Target:       targetPx,
		Qty:          qty,
		PositionSize: math.Round(entryPx*float64(qty)*100) / 100,
		Confidence:   confidence,
		LotSize:      qty,
	}
}

// resolveOptionPricing returns pricing from the newest fresh, unexpired options signal that matches optType
// (CE/PE; WAIT signals are accepted for their ATM premium). priced=false means only placeholder values
// were available and must not be traded.
func (m *ResearchManager) resolveOptionPricing(ctx context.Context, symbol, optType string, now time.Time) (premium, strike float64, expiry time.Time, lotSize int, priced bool) {
	premium = defaultFallbackPremium
	lotSize = clients.FallbackLotSize(symbol)
	if m.store == nil {
		return
	}
	if sigs, err := m.store.GetRecentOptionsSignals(ctx, symbol, 5); err == nil {
		for _, raw := range sigs {
			s, ok := usableOptionsSignal(raw, optType, now, true)
			if !ok {
				continue
			}
			premium = s.Premium
			strike = s.Strike
			expiry = s.Expiry
			if s.LotSize > 0 {
				lotSize = s.LotSize
			}
			priced = true
			return
		}
	}
	return
}

// maxOptionsSignalAge bounds how old an options_signal may be and still price a trade (data freshness, not strategy).
const maxOptionsSignalAge = 30 * time.Minute

var istZone = time.FixedZone("IST", 5*3600+1800)

// consensusOptionType maps consensus direction to the option to buy.
func consensusOptionType(direction string) string {
	switch strings.ToLower(direction) {
	case "bullish":
		return "CE"
	case "bearish":
		return "PE"
	}
	return ""
}

// usableOptionsSignal reports whether an options signal can price a trade now. It must be priced, at most
// maxOptionsSignalAge old, not expired, and CE/PE matching want (WAIT only when allowWait). An unknown
// expiry (NULL stored as 1970-01-01) is cleared so downstream picks the nearest live expiry.
func usableOptionsSignal(s storage.OptionsSignal, want string, now time.Time, allowWait bool) (storage.OptionsSignal, bool) {
	if s.Premium <= 0 {
		return s, false
	}
	if s.CreatedAt.IsZero() || now.Sub(s.CreatedAt) > maxOptionsSignalAge {
		return s, false
	}
	switch s.Direction {
	case "CE", "PE":
		if want != "" && s.Direction != want {
			return s, false
		}
	case "WAIT":
		if !allowWait {
			return s, false
		}
	default:
		return s, false
	}
	if s.Expiry.Year() <= 1970 {
		s.Expiry = time.Time{}
	} else {
		today := now.In(istZone)
		todayDate := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
		exp := time.Date(s.Expiry.Year(), s.Expiry.Month(), s.Expiry.Day(), 0, 0, 0, 0, time.UTC)
		if exp.Before(todayDate) {
			return s, false
		}
	}
	return s, true
}

// activePaperPositions is the consensus track's open-position count the gate checks against
// risk.max_positions. Generated strategies have their own limit and cannot crowd it out.
func (m *ResearchManager) activePaperPositions() int {
	if m.paperTrader == nil {
		return 0
	}
	return m.paperTrader.OpenCount(false)
}

func (m *ResearchManager) resolveLiveSpot(ctx context.Context, symbol string, reports []*agents.AgentReport) float64 {
	for _, r := range reports {
		if r == nil || r.Data == nil {
			continue
		}
		if v, ok := r.Data["nifty_ltp"].(float64); ok && v > 0 {
			return v
		}
	}
	if m.store != nil {
		for _, key := range []string{"Nifty 50", symbol} {
			if ticks, err := m.store.GetRecentTicks(ctx, key, 1); err == nil && len(ticks) > 0 && ticks[0].LTP > 0 {
				return ticks[0].LTP
			}
		}
	}
	return 100.0
}
