package agents

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// OptionChainProvider abstracts Angel quote & option chain calls.
type OptionChainProvider interface {
	GetQuote(ctx context.Context, exchange, symbol, token string) (*clients.Quote, error)
	GetOptionChain(ctx context.Context, symbol, expiry string, tokens []string) ([]clients.OptionQuote, error)
}

// Scoring weights and thresholds.
//
// HEURISTIC: every weight and threshold below is a hand-set heuristic, not a validated edge.
// None of them has been backtested or tested out of sample. Treat the score as a rough
// summary of the chain, not as a probability.
const (
	wallSkewWeight    = 0.15 // heuristic: room-to-walls skew between put wall and call wall
	wallSkewMin       = 0.20 // heuristic: ignore skews smaller than this
	oiFlowWeight      = 0.30 // heuristic: put-vs-call OI added since the previous snapshot
	oiFlowLabelMin    = 0.20 // heuristic: |flow| at which we call it put/call writing
	oiFlowMinShare    = 0.01 // heuristic: OI change below 1% of total OI is noise
	oiFlowMaxAge      = 15 * time.Minute
	pcrLevelWeight    = 0.25 // heuristic: near-ATM OI PCR above 1.2 / below 0.7
	pcrTrendWeight    = 0.10 // heuristic: PCR rising / falling over recent cycles
	maxPainWeight     = 0.15 // heuristic: pull toward max pain, only close to expiry
	maxPainMaxDays    = 2    // max pain is only scored when expiry is at most this many calendar days away
	ivRichPercentile  = 80.0 // IV percentile above which confidence is halved (not a direction)
	ivRichConfidence  = 0.5
	strikesEachSide   = 10
	stopLossFraction  = 0.30 // premium stop distance used by the signal and the budget check
	minEntryPremium   = 15.0
	maxSpreadFraction = 0.05
	minContractOI     = 10000
	minContractVolume = 1000
)

var istLoc = time.FixedZone("IST", 5*3600+30*60)

// OptionsChainVersion is recorded with every scorecard prediction; bump it whenever this agent's logic changes.
const OptionsChainVersion = "2026-12-20"

// OptionsAnalysis holds the computed OI, IV, PCR, MaxPain, and Score metrics.
type OptionsAnalysis struct {
	Symbol          string  `json:"symbol"`
	Spot            float64 `json:"spot"`
	TotalCallOI     int     `json:"total_call_oi"`
	TotalPutOI      int     `json:"total_put_oi"`
	MaxCallOIStrike float64 `json:"max_call_oi_strike"`
	MaxPutOIStrike  float64 `json:"max_put_oi_strike"`
	// WallSkew = (roomUp - roomDown) / (roomUp + roomDown) when put wall < spot < call wall, else 0.
	WallSkew float64 `json:"wall_skew"`
	// Buildup labels OI flow since the previous snapshot: put_writing, call_writing or neutral.
	Buildup string `json:"buildup"`
	// OIFlow = (dPutOI - dCallOI) / (|dPutOI| + |dCallOI|) over matched contracts; 0 when not measured.
	OIFlow       float64 `json:"oi_flow"`
	ATMIV        float64 `json:"atm_iv"`
	IVSkew       float64 `json:"iv_skew"` // informational only, not scored
	IVPercentile float64 `json:"iv_percentile"`
	IVRich       bool    `json:"iv_rich"`
	// OIPCR is a near-ATM PCR: it covers only the strikes fetched around spot, not the whole chain.
	OIPCR     float64 `json:"oi_pcr"`
	VolumePCR float64 `json:"volume_pcr"`
	PCRTrend  string  `json:"pcr_trend"` // rising, falling, flat
	MaxPain   float64 `json:"max_pain"`
	// MaxPainActive is true when expiry is at most maxPainMaxDays away, the only time max pain is scored.
	MaxPainActive bool    `json:"max_pain_active"`
	Score         float64 `json:"score"`
	Direction     string  `json:"direction"` // bullish, bearish, neutral
	Confidence    float64 `json:"confidence"`
}

// RiskBudget is the release gate's per-trade limits, used to pick an affordable strike.
type RiskBudget struct {
	MaxRiskPerTrade float64
	MaxPerPosition  float64
}

// OptionsChainAgent fetches and analyzes NIFTY + BANKNIFTY options chains.
type OptionsChainAgent struct {
	provider  OptionChainProvider
	yahoo     *clients.YahooClient
	nfoMaster *clients.NFOMaster
	store     *storage.Store
	tokensFn  func(symbol string) (expiry string, tokens []string)
	budget    RiskBudget
}

// NewOptionsChainAgent constructs an OptionsChainAgent.
func NewOptionsChainAgent(provider OptionChainProvider, store *storage.Store, tokensFn func(symbol string) (string, []string)) *OptionsChainAgent {
	return &OptionsChainAgent{
		provider:  provider,
		yahoo:     clients.NewYahooClient("", nil),
		nfoMaster: clients.NewNFOMaster(""),
		store:     store,
		tokensFn:  tokensFn,
	}
}

// SetRiskBudget sets the release gate limits used when selecting a strike. Zero values skip the budget checks.
func (a *OptionsChainAgent) SetRiskBudget(maxRiskPerTrade, maxPerPosition float64) {
	a.budget = RiskBudget{MaxRiskPerTrade: maxRiskPerTrade, MaxPerPosition: maxPerPosition}
}

// Name returns the agent identifier.
func (a *OptionsChainAgent) Name() string { return "options_chain" }

// ComputeMaxPain finds the strike minimizing total writer pain:
// CE pain = OI * (test - strike) for strike < test; PE pain = OI * (strike - test) for strike > test.
func ComputeMaxPain(quotes []clients.OptionQuote) float64 {
	if len(quotes) == 0 {
		return 0
	}
	strikeSet := make(map[float64]struct{})
	for _, q := range quotes {
		strikeSet[q.Strike] = struct{}{}
	}
	candidates := make([]float64, 0, len(strikeSet))
	for k := range strikeSet {
		candidates = append(candidates, k)
	}
	sort.Float64s(candidates)

	best := candidates[0]
	minPain := math.Inf(1)
	for _, test := range candidates {
		var pain float64
		for _, q := range quotes {
			if q.OptionType == "CE" && q.Strike < test {
				pain += float64(q.OI) * (test - q.Strike)
			} else if q.OptionType == "PE" && q.Strike > test {
				pain += float64(q.OI) * (q.Strike - test)
			}
		}
		if pain < minPain {
			minPain = pain
			best = test
		}
	}
	return best
}

// ScoreFactor is one named contribution to the options score.
type ScoreFactor struct {
	Name  string  `json:"name"`
	Value float64 `json:"value"`
}

// scoreFactors returns the non-zero contributions to the score. The score is their sum, and the
// signal's reasons are the largest of them, so both always agree.
func scoreFactors(an OptionsAnalysis) []ScoreFactor {
	var fs []ScoreFactor
	add := func(name string, v float64) {
		if v != 0 {
			fs = append(fs, ScoreFactor{Name: name, Value: v})
		}
	}
	if math.Abs(an.WallSkew) >= wallSkewMin {
		name := "more_room_to_call_wall"
		if an.WallSkew < 0 {
			name = "more_room_to_put_wall"
		}
		add(name, wallSkewWeight*an.WallSkew)
	}
	if an.OIFlow != 0 {
		name := an.Buildup
		if name == "" || name == "neutral" {
			name = "oi_flow_weak"
		}
		add(name, oiFlowWeight*an.OIFlow)
	}
	if an.OIPCR > 1.2 {
		add("PCR_oversold", pcrLevelWeight)
	} else if an.OIPCR > 0 && an.OIPCR < 0.7 {
		add("PCR_overbought", -pcrLevelWeight)
	}
	switch an.PCRTrend {
	case "rising":
		add("PCR_rising", pcrTrendWeight)
	case "falling":
		add("PCR_falling", -pcrTrendWeight)
	}
	if an.MaxPainActive && an.MaxPain > 0 {
		if an.Spot < an.MaxPain {
			add("max_pain_above_spot", maxPainWeight)
		} else if an.Spot > an.MaxPain {
			add("max_pain_below_spot", -maxPainWeight)
		}
	}
	return fs
}

// computeOIFlow measures OI added on puts vs calls since prevSnap. It returns ok=false (neutral) when
// the previous snapshot is missing, from another trading day, older than oiFlowMaxAge, or when the
// matched OI change is below oiFlowMinShare of current total OI. Premiums are not used.
func computeOIFlow(quotes []clients.OptionQuote, expiry time.Time, prevSnap []storage.OptionsSnapshotRow, now time.Time) (float64, bool) {
	if len(prevSnap) == 0 {
		return 0, false
	}
	captured := prevSnap[0].CapturedAt
	if captured.IsZero() {
		return 0, false
	}
	age := now.Sub(captured)
	if age > oiFlowMaxAge || age < -time.Minute {
		return 0, false
	}
	if captured.In(istLoc).Format("2006-01-02") != now.In(istLoc).Format("2006-01-02") {
		return 0, false
	}

	type key struct {
		expiry string
		strike float64
		typ    string
	}
	prev := make(map[key]int, len(prevSnap))
	for _, p := range prevSnap {
		prev[key{p.Expiry.Format("2006-01-02"), p.Strike, p.OptionType}] = p.OI
	}
	curExp := expiry.Format("2006-01-02")
	var dPut, dCall float64
	var totalOI float64
	for _, q := range quotes {
		totalOI += float64(q.OI)
		prevOI, ok := prev[key{curExp, q.Strike, q.OptionType}]
		if !ok {
			continue
		}
		d := float64(q.OI - prevOI)
		switch q.OptionType {
		case "PE":
			dPut += d
		case "CE":
			dCall += d
		}
	}
	total := math.Abs(dPut) + math.Abs(dCall)
	if total == 0 || total < oiFlowMinShare*totalOI {
		return 0, false
	}
	return (dPut - dCall) / total, true
}

// daysToExpiry counts IST calendar days from now to expiry; -1 when expiry is unknown.
func daysToExpiry(expiry, now time.Time) int {
	if expiry.IsZero() || expiry.Year() <= 1970 {
		return -1
	}
	t := now.In(istLoc)
	today := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	exp := time.Date(expiry.Year(), expiry.Month(), expiry.Day(), 0, 0, 0, 0, time.UTC)
	return int(math.Round(exp.Sub(today).Hours() / 24))
}

// AnalyzeOptionsChain computes OI, IV, PCR, MaxPain and the weighted score for one expiry.
// expiry is the contract expiry the quotes belong to; now is the analysis time.
func AnalyzeOptionsChain(symbol string, spot float64, expiry, now time.Time, quotes []clients.OptionQuote, prevSnap []storage.OptionsSnapshotRow, pcrHist, ivHist []float64) OptionsAnalysis {
	res := OptionsAnalysis{Symbol: symbol, Spot: spot, Buildup: "neutral", PCRTrend: "flat"}
	if len(quotes) == 0 {
		res.Direction = "neutral"
		return res
	}

	var ceVol, peVol int
	var maxCEOI, maxPEOI int
	var atmCEIV, atmPEIV float64
	bestATMDistCE, bestATMDistPE := math.Inf(1), math.Inf(1)

	for _, q := range quotes {
		if q.OptionType == "CE" {
			res.TotalCallOI += q.OI
			ceVol += q.Volume
			if q.OI > maxCEOI {
				maxCEOI = q.OI
				res.MaxCallOIStrike = q.Strike
			}
			if d := math.Abs(q.Strike - spot); d < bestATMDistCE && q.IV > 0 {
				bestATMDistCE = d
				atmCEIV = q.IV
			}
		} else if q.OptionType == "PE" {
			res.TotalPutOI += q.OI
			peVol += q.Volume
			if q.OI > maxPEOI {
				maxPEOI = q.OI
				res.MaxPutOIStrike = q.Strike
			}
			if d := math.Abs(q.Strike - spot); d < bestATMDistPE && q.IV > 0 {
				bestATMDistPE = d
				atmPEIV = q.IV
			}
		}
	}

	if res.TotalCallOI > 0 {
		res.OIPCR = math.Round((float64(res.TotalPutOI)/float64(res.TotalCallOI))*1000) / 1000
	}
	if ceVol > 0 {
		res.VolumePCR = math.Round((float64(peVol)/float64(ceVol))*1000) / 1000
	}
	// Max pain is always computed and stored; it is only scored close to expiry.
	res.MaxPain = ComputeMaxPain(quotes)
	if d := daysToExpiry(expiry, now); d >= 0 && d <= maxPainMaxDays {
		res.MaxPainActive = true
	}
	res.ATMIV = math.Round(((atmCEIV+atmPEIV)/2.0)*100) / 100
	res.IVSkew = math.Round((atmCEIV-atmPEIV)*100) / 100

	// IV percentile vs history. IV level says how expensive options are, not which way the market goes,
	// so it does not move the score; rich IV only lowers confidence below.
	if len(ivHist) > 0 && res.ATMIV > 0 {
		cnt := 0
		for _, v := range ivHist {
			if v <= res.ATMIV {
				cnt++
			}
		}
		res.IVPercentile = math.Round((float64(cnt)/float64(len(ivHist)))*10000) / 100
	} else if res.ATMIV > 0 {
		res.IVPercentile = 50.0
	}
	res.IVRich = res.IVPercentile > ivRichPercentile

	// PCR trend from last DB values (newest first in GetPCRHistory).
	if len(pcrHist) >= 2 {
		oldest := pcrHist[len(pcrHist)-1]
		if res.OIPCR > oldest+0.05 {
			res.PCRTrend = "rising"
		} else if res.OIPCR < oldest-0.05 {
			res.PCRTrend = "falling"
		}
	}

	// Walls: a single symmetric factor, only when spot sits between the put wall and the call wall.
	putWall, callWall := res.MaxPutOIStrike, res.MaxCallOIStrike
	if putWall > 0 && putWall < spot && spot < callWall {
		roomUp := callWall - spot
		roomDown := spot - putWall
		res.WallSkew = math.Round(((roomUp-roomDown)/(roomUp+roomDown))*1000) / 1000
	}

	// OI flow by side since the previous snapshot.
	if flow, ok := computeOIFlow(quotes, expiry, prevSnap, now); ok {
		res.OIFlow = math.Round(flow*1000) / 1000
		switch {
		case res.OIFlow >= oiFlowLabelMin:
			res.Buildup = "put_writing"
		case res.OIFlow <= -oiFlowLabelMin:
			res.Buildup = "call_writing"
		}
	}

	var score float64
	for _, f := range scoreFactors(res) {
		score += f.Value
	}
	res.Score = math.Round(score*1000) / 1000
	res.Direction = "neutral"
	if res.Score > 0.2 {
		res.Direction = "bullish"
	} else if res.Score < -0.2 {
		res.Direction = "bearish"
	}
	conf := math.Min(math.Abs(res.Score), 1.0)
	if res.IVRich {
		conf *= ivRichConfidence
	}
	res.Confidence = math.Round(conf*1000) / 1000
	return res
}

// ComputeSpreadPct computes bid-ask spread percentage relative to midpoint.
func ComputeSpreadPct(bid, ask float64) float64 {
	if ask > bid && ask > 0 {
		mid := (bid + ask) / 2.0
		if mid > 0 {
			return math.Round(((ask-bid)/mid)*10000) / 100
		}
	}
	return 0.0
}

// LotSizeForSymbol is the fallback lot size when the scrip master has none: 30 for BANKNIFTY, 65 for NIFTY.
// It logs a warning, because these constants go stale whenever the exchange revises lot sizes.
func LotSizeForSymbol(symbol string) int {
	lot := clients.FallbackLotSize(symbol)
	log.Warn().Str("symbol", symbol).Int("lot_size", lot).Msg("options_chain using fallback lot size; scrip master lot size unavailable")
	return lot
}

// NFOMaster returns the agent's scrip master, so other code can resolve lot sizes from it.
func (a *OptionsChainAgent) NFOMaster() *clients.NFOMaster { return a.nfoMaster }

// resolveLotSize prefers the scrip master's lot size and falls back to LotSizeForSymbol.
func (a *OptionsChainAgent) resolveLotSize(ctx context.Context, symbol string) int {
	if a.nfoMaster != nil {
		if lot := a.nfoMaster.LotSize(ctx, symbol); lot > 0 {
			return lot
		}
	}
	return LotSizeForSymbol(symbol)
}

// BuildOptionsSnapshot constructs an enriched OptionsSnapshotRow with bid/ask/spread/lot_size/token.
func BuildOptionsSnapshot(symbol string, expDate time.Time, oq clients.OptionQuote, lotSize int) storage.OptionsSnapshotRow {
	return storage.OptionsSnapshotRow{
		Symbol:     symbol,
		Expiry:     expDate,
		Strike:     oq.Strike,
		OptionType: oq.OptionType,
		OI:         oq.OI,
		Volume:     oq.Volume,
		IV:         oq.IV,
		LTP:        oq.LTP,
		ChangeOI:   oq.ChangeOI,
		Bid:        oq.Bid,
		Ask:        oq.Ask,
		SpreadPct:  ComputeSpreadPct(oq.Bid, oq.Ask),
		LotSize:    lotSize,
		Token:      oq.Token,
	}
}

// strikeChoice is the outcome of selectStrike.
type strikeChoice struct {
	quote   clients.OptionQuote
	entry   float64
	found   bool
	binding string // why nothing fit, when found is false
}

// entryPrice is what we would pay: the ask when quoted, else the last traded price.
func entryPrice(q clients.OptionQuote) float64 {
	if q.Ask > 0 {
		return q.Ask
	}
	return q.LTP
}

// selectStrike walks from ATM outward on the OTM side and returns the first contract that passes the
// liquidity checks and fits the risk budget. A zero budget value skips that budget check.
func selectStrike(direction string, spot float64, quotes []clients.OptionQuote, lotSize int, budget RiskBudget) strikeChoice {
	var side []clients.OptionQuote
	for _, q := range quotes {
		if q.OptionType == direction {
			side = append(side, q)
		}
	}
	if len(side) == 0 {
		return strikeChoice{binding: "no " + direction + " quotes"}
	}
	atm := side[0].Strike
	for _, q := range side {
		if math.Abs(q.Strike-spot) < math.Abs(atm-spot) {
			atm = q.Strike
		}
	}
	var path []clients.OptionQuote
	for _, q := range side {
		if (direction == "CE" && q.Strike >= atm) || (direction == "PE" && q.Strike <= atm) {
			path = append(path, q)
		}
	}
	sort.Slice(path, func(i, j int) bool {
		if direction == "CE" {
			return path[i].Strike < path[j].Strike
		}
		return path[i].Strike > path[j].Strike
	})

	lot := float64(lotSize)
	maxEntry := math.Inf(1)
	if budget.MaxPerPosition > 0 && lot > 0 {
		maxEntry = math.Min(maxEntry, budget.MaxPerPosition/lot)
	}
	if budget.MaxRiskPerTrade > 0 && lot > 0 {
		maxEntry = math.Min(maxEntry, budget.MaxRiskPerTrade/(stopLossFraction*lot))
	}
	rejected := map[string]int{}
	for _, q := range path {
		entry := entryPrice(q)
		switch {
		case entry < minEntryPremium:
			rejected["premium<15"]++
			continue
		case q.Bid > 0 && q.Ask > 0 && (q.Ask-q.Bid)/q.Ask > maxSpreadFraction:
			rejected["spread>5%"]++
			continue
		case q.OI < minContractOI || q.Volume < minContractVolume:
			rejected["thin_oi_or_volume"]++
			continue
		case budget.MaxPerPosition > 0 && entry*lot > budget.MaxPerPosition:
			rejected["max_per_position"]++
			continue
		case budget.MaxRiskPerTrade > 0 && entry*stopLossFraction*lot > budget.MaxRiskPerTrade:
			rejected["max_risk_per_trade"]++
			continue
		}
		return strikeChoice{quote: q, entry: entry, found: true}
	}

	keys := make([]string, 0, len(rejected))
	for k := range rejected {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", k, rejected[k]))
	}
	binding := "rejected " + strings.Join(parts, " ")
	if !math.IsInf(maxEntry, 1) {
		binding = fmt.Sprintf("needs premium <= %.2f; %s", math.Floor(maxEntry*100)/100, binding)
	}
	return strikeChoice{binding: binding}
}

// BuildOptionsSignal constructs a CE/PE/WAIT OptionsSignal: the first OTM-side strike that is liquid and
// fits the risk budget, entry at the ask, 30% stop, and the top 3 score factors as reasons.
func BuildOptionsSignal(symbol string, spot float64, expiry time.Time, quotes []clients.OptionQuote, an OptionsAnalysis, lotSize int, budget RiskBudget) storage.OptionsSignal {
	direction := "WAIT"
	if an.Confidence >= 0.3 {
		if an.Score > 0 {
			direction = "CE"
		} else if an.Score < 0 {
			direction = "PE"
		}
	}

	if an.Spot == 0 {
		an.Spot = spot
	}
	factors := scoreFactors(an)
	sort.SliceStable(factors, func(i, j int) bool { return math.Abs(factors[i].Value) > math.Abs(factors[j].Value) })
	if len(factors) > 3 {
		factors = factors[:3]
	}
	names := make([]string, 0, len(factors)+2)
	for _, f := range factors {
		names = append(names, f.Name)
	}
	if an.IVRich {
		names = append(names, "IV_rich")
	}

	selectedStrike, premium := 0.0, 0.0
	if direction == "CE" || direction == "PE" {
		choice := selectStrike(direction, spot, quotes, lotSize, budget)
		if choice.found {
			selectedStrike = choice.quote.Strike
			premium = choice.entry
		} else {
			direction = "WAIT"
			names = append([]string{"no contract fits risk budget (" + choice.binding + ")"}, names...)
		}
	}

	reason := strings.Join(names, ", ")
	if direction == "WAIT" && reason == "" {
		reason = "insufficient confluence"
	}

	stopLoss := math.Round(premium*(1-stopLossFraction)*100) / 100
	conf100 := math.Round(an.Confidence*10000) / 100

	return storage.OptionsSignal{
		Symbol:     symbol,
		Direction:  direction,
		Confidence: conf100,
		Strike:     selectedStrike,
		Expiry:     expiry,
		Premium:    premium,
		LotSize:    lotSize,
		StopLoss:   stopLoss,
		Reason:     reason,
		Context: map[string]any{
			"pcr":             an.OIPCR,
			"max_pain":        an.MaxPain,
			"max_pain_active": an.MaxPainActive,
			"iv_pct":          an.IVPercentile,
			"iv_rich":         an.IVRich,
			"buildup":         an.Buildup,
			"oi_flow":         an.OIFlow,
			"wall_skew":       an.WallSkew,
			"lot_size":        lotSize,
		},
	}
}

// Run fetches and analyzes NIFTY + BANKNIFTY options chains and stores snapshots/reports/signals.
func (a *OptionsChainAgent) Run(ctx context.Context) (*AgentReport, error) {
	now := time.Now().UTC()
	symbols := []string{"NIFTY", "BANKNIFTY"}
	analyses := make(map[string]OptionsAnalysis)
	var signals []Signal

	for _, sym := range symbols {
		q, err := a.provider.GetQuote(ctx, "NSE", sym, clients.AngelSymbolTokens[sym])
		if err != nil {
			if a.yahoo != nil {
				if yq, yerr := a.yahoo.GetQuote(ctx, sym, clients.AngelSymbolTokens[sym]); yerr == nil {
					log.Warn().Err(err).Str("symbol", sym).Float64("ltp", yq.LTP).Msg("options_chain spot quote fallback to yfinance")
					q = yq
					err = nil
				}
			}
			if err != nil {
				log.Warn().Err(err).Str("symbol", sym).Msg("options_chain spot quote failed")
				continue
			}
		}
		expiry := now.Format("2006-01-02")
		var tokens []string
		if a.tokensFn != nil {
			expiry, tokens = a.tokensFn(sym)
		} else if a.nfoMaster != nil {
			// 10 strikes each side = 21 strikes x CE/PE = 42 tokens; GetOptionChain batches at Angel's 50-token limit.
			expiry, tokens = a.nfoMaster.GetATMOptionTokens(ctx, sym, q.LTP, strikesEachSide)
		}
		if len(tokens) == 0 {
			log.Warn().Str("symbol", sym).Msg("options_chain no NFO tokens resolved")
			continue
		}
		quotes, err := a.provider.GetOptionChain(ctx, sym, expiry, tokens)
		if err != nil || len(quotes) == 0 {
			log.Warn().Err(err).Str("symbol", sym).Int("quotes", len(quotes)).Msg("options_chain fetch failed")
			continue
		}
		lotSize := a.resolveLotSize(ctx, sym)

		var prevSnap []storage.OptionsSnapshotRow
		var pcrHist, ivHist []float64
		expDate, parseErr := time.Parse("2006-01-02", expiry)
		if parseErr != nil {
			expDate = time.Time{}
		}
		storeExp := expDate
		if storeExp.IsZero() {
			storeExp = now
		}
		if a.store != nil {
			// Read the previous snapshot BEFORE inserting this one, so OI flow compares against the last cycle.
			var prevSnapErr error
			prevSnap, prevSnapErr = a.store.GetLatestOptionsSnapshot(ctx, sym)
			if prevSnapErr != nil {
				log.Warn().Err(prevSnapErr).Msg("get latest options snapshot failed")
			}
			var pcrHistErr error
			pcrHist, pcrHistErr = a.store.GetPCRHistory(ctx, sym, 5)
			if pcrHistErr != nil {
				log.Warn().Err(pcrHistErr).Msg("get pcr history failed")
			}
			var ivHistErr error
			ivHist, ivHistErr = a.store.GetHistoricalIVSeries(ctx, sym, 100)
			if ivHistErr != nil {
				log.Warn().Err(ivHistErr).Msg("get historical iv series failed")
			}
			liveIV, liveIVErr := a.store.GetIVHistory(ctx, sym, 20)
			if liveIVErr != nil {
				log.Warn().Err(liveIVErr).Msg("get iv history failed")
			}
			ivHist = append(ivHist, liveIV...)
			// Every fetched contract is stored on every fresh run, whatever the signal (WAIT included):
			// this table is the project's only option price history.
			failed := 0
			for _, oq := range quotes {
				row := BuildOptionsSnapshot(sym, storeExp, oq, lotSize)
				row.CapturedAt = now // one timestamp per cycle, so the next cycle can read the whole snapshot back
				if _, err := a.store.InsertOptionsSnapshot(ctx, row); err != nil {
					failed++
				}
			}
			if failed > 0 {
				log.Warn().Str("symbol", sym).Int("failed", failed).Int("contracts", len(quotes)).Msg("options_chain snapshot rows not stored")
			}
		}

		an := AnalyzeOptionsChain(sym, q.LTP, expDate, now, quotes, prevSnap, pcrHist, ivHist)
		analyses[sym] = an
		sig := Signal{
			Type:      "options_analysis",
			Symbol:    sym,
			Direction: an.Direction,
			Strength:  an.Confidence,
		}
		signals = append(signals, sig)

		if a.store != nil {
			dataMap := map[string]any{
				"spot":               an.Spot,
				"oi_pcr":             an.OIPCR,
				"volume_pcr":         an.VolumePCR,
				"atm_iv":             an.ATMIV,
				"iv_skew":            an.IVSkew,
				"iv_percentile":      an.IVPercentile,
				"iv_rich":            an.IVRich,
				"max_pain":           an.MaxPain,
				"max_pain_active":    an.MaxPainActive,
				"max_call_oi_strike": an.MaxCallOIStrike,
				"max_put_oi_strike":  an.MaxPutOIStrike,
				"wall_skew":          an.WallSkew,
				"buildup":            an.Buildup,
				"oi_flow":            an.OIFlow,
				"lot_size":           lotSize,
				"contracts_fetched":  len(quotes),
				"score":              an.Score,
			}
			if _, err := a.store.InsertReport(ctx, a.Name(), "options_analysis", sym, dataMap, an.Confidence); err != nil {
				log.Warn().Err(err).Msg("insert report failed")
			}
			if _, err := a.store.InsertSignal(ctx, a.Name(), sig.Type, sig.Symbol, sig.Direction, sig.Strength, dataMap); err != nil {
				log.Warn().Err(err).Msg("insert signal failed")
			}
			optSig := BuildOptionsSignal(sym, q.LTP, storeExp, quotes, an, lotSize, a.budget)
			if _, err := a.store.InsertOptionsSignal(ctx, optSig); err != nil {
				log.Warn().Err(err).Msg("insert options signal failed")
			}
		}
	}

	if len(analyses) == 0 {
		return nil, fmt.Errorf("no options chain data fetched")
	}

	niftyAn, ok := analyses["NIFTY"]
	conf := 0.0
	if ok {
		conf = niftyAn.Confidence
	}
	return &AgentReport{
		Agent:      a.Name(),
		ReportType: "options_analysis",
		Symbol:     "NIFTY",
		Data:       map[string]any{"analyses": analyses},
		Signals:    signals,
		Confidence: conf,
		Timestamp:  now,
	}, nil
}
