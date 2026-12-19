package gate

import (
	"fmt"
	"math"
	"time"

	"github.com/harshkushwah5/LVHub/internal/config"
)

// SignalCandidate represents a consensus trade recommendation entering the Release Gate.
type SignalCandidate struct {
	Symbol       string  `json:"symbol"`
	Direction    string  `json:"direction"`
	Strategy     string  `json:"strategy"`
	EntryPrice   float64 `json:"entry_price"`
	StopLoss     float64 `json:"stop_loss"`
	Target       float64 `json:"target"`
	Qty          int     `json:"qty"`
	PositionSize float64 `json:"position_size"`
	Confidence   float64 `json:"confidence"`
	// LotSize, when > 0, means Qty must stay a whole number of lots (F&O contracts).
	LotSize int `json:"lot_size,omitempty"`
}

// GateDecision is the outcome of ReleaseGate.Evaluate.
type GateDecision struct {
	Approved     bool            `json:"approved"`
	Reasons      []string        `json:"reasons"`
	Candidate    SignalCandidate `json:"candidate"`
	ReducedSize  bool            `json:"reduced_size"`
}

// ReleaseGate enforces market hours, daily loss kill switch, position count, size cap, and max risk per trade.
type ReleaseGate struct {
	risk              config.RiskConfig
	enforceMarketHrs  bool
	nowFn             func() time.Time
}

// NewReleaseGate constructs a ReleaseGate with configured risk limits.
func NewReleaseGate(risk config.RiskConfig, enforceMarketHours bool) *ReleaseGate {
	if risk.MaxPerPosition <= 0 {
		risk.MaxPerPosition = 6500
	}
	if risk.MaxPositions <= 0 {
		risk.MaxPositions = 3
	}
	if risk.MaxRiskPerTrade <= 0 {
		risk.MaxRiskPerTrade = 750
	}
	if risk.DailyLossLimit <= 0 {
		risk.DailyLossLimit = 2000
	}
	return &ReleaseGate{
		risk:             risk,
		enforceMarketHrs: enforceMarketHours,
		nowFn:            time.Now,
	}
}

// IsMarketHoursIST returns true if t is Mon-Fri between 09:15 and 15:30 IST.
func IsMarketHoursIST(t time.Time) bool {
	ist, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		ist = time.FixedZone("IST", 5*3600+1800)
	}
	local := t.In(ist)
	if local.Weekday() == time.Saturday || local.Weekday() == time.Sunday {
		return false
	}
	hm := local.Hour()*60 + local.Minute()
	return hm >= (9*60+15) && hm <= (15*60+30)
}

// Evaluate validates a SignalCandidate against all Release Gate rules.
func (g *ReleaseGate) Evaluate(cand SignalCandidate, dailyLoss float64, activePositions int) GateDecision {
	dec := GateDecision{Approved: true, Candidate: cand}

	if g.enforceMarketHrs && !IsMarketHoursIST(g.nowFn()) {
		dec.Approved = false
		dec.Reasons = append(dec.Reasons, "outside NSE market hours (09:15-15:30 IST)")
	}
	if dailyLoss >= g.risk.DailyLossLimit {
		dec.Approved = false
		dec.Reasons = append(dec.Reasons, fmt.Sprintf("daily loss kill switch triggered: %.2f >= %.2f", dailyLoss, g.risk.DailyLossLimit))
	}
	if activePositions >= g.risk.MaxPositions {
		dec.Approved = false
		dec.Reasons = append(dec.Reasons, fmt.Sprintf("max active positions reached: %d >= %d", activePositions, g.risk.MaxPositions))
	}

	if dec.Candidate.PositionSize > g.risk.MaxPerPosition && g.risk.MaxPerPosition > 0 {
		dec.Candidate.PositionSize = g.risk.MaxPerPosition
		if dec.Candidate.EntryPrice > 0 {
			qty := int(math.Floor(g.risk.MaxPerPosition / dec.Candidate.EntryPrice))
			if lot := dec.Candidate.LotSize; lot > 0 {
				// Options trade in whole lots: round DOWN so the reduced size never exceeds the cap.
				qty = (qty / lot) * lot
				dec.Candidate.PositionSize = math.Round(dec.Candidate.EntryPrice*float64(qty)*100) / 100
			}
			dec.Candidate.Qty = qty
		}
		dec.ReducedSize = true
		if dec.Candidate.LotSize > 0 && dec.Candidate.Qty < dec.Candidate.LotSize {
			dec.Approved = false
			dec.Reasons = append(dec.Reasons, fmt.Sprintf("one lot (%d) exceeds max_per_position %.2f", dec.Candidate.LotSize, g.risk.MaxPerPosition))
		}
	}

	riskAmount := math.Abs(dec.Candidate.EntryPrice-dec.Candidate.StopLoss) * float64(dec.Candidate.Qty)
	if riskAmount > g.risk.MaxRiskPerTrade {
		dec.Approved = false
		dec.Reasons = append(dec.Reasons, fmt.Sprintf("trade risk %.2f exceeds max_risk_per_trade %.2f", riskAmount, g.risk.MaxRiskPerTrade))
	}

	return dec
}
