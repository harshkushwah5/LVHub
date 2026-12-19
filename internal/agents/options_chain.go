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

// OptionsAnalysis holds the computed OI, IV, PCR, MaxPain, and Score metrics.
type OptionsAnalysis struct {
	Symbol          string  `json:"symbol"`
	Spot            float64 `json:"spot"`
	TotalCallOI     int     `json:"total_call_oi"`
	TotalPutOI      int     `json:"total_put_oi"`
	MaxCallOIStrike float64 `json:"max_call_oi_strike"`
	MaxPutOIStrike  float64 `json:"max_put_oi_strike"`
	Buildup         string  `json:"buildup"` // long_buildup, short_buildup, long_unwinding, short_covering
	ATMIV           float64 `json:"atm_iv"`
	IVSkew          float64 `json:"iv_skew"`
	IVPercentile    float64 `json:"iv_percentile"`
	OIPCR           float64 `json:"oi_pcr"`
	VolumePCR       float64 `json:"volume_pcr"`
	PCRTrend        string  `json:"pcr_trend"` // rising, falling, flat
	MaxPain         float64 `json:"max_pain"`
	Score           float64 `json:"score"`
	Direction       string  `json:"direction"` // bullish, bearish, neutral
	Confidence      float64 `json:"confidence"`
}

// OptionsChainAgent fetches and analyzes NIFTY + BANKNIFTY options chains.
type OptionsChainAgent struct {
	provider  OptionChainProvider
	yahoo     *clients.YahooClient
	nfoMaster *clients.NFOMaster
	store     *storage.Store
	tokensFn  func(symbol string) (expiry string, tokens []string)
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

// AnalyzeOptionsChain computes OI, IV, PCR, MaxPain, and the exact Week 1 weighted score.
func AnalyzeOptionsChain(symbol string, spot float64, quotes []clients.OptionQuote, prevSnap []storage.OptionsSnapshotRow, pcrHist, ivHist []float64) OptionsAnalysis {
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
	res.MaxPain = ComputeMaxPain(quotes)
	res.ATMIV = math.Round(((atmCEIV+atmPEIV)/2.0)*100) / 100
	res.IVSkew = math.Round((atmCEIV-atmPEIV)*100) / 100

	// IV percentile vs last 20 days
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

	// PCR trend from last 5 DB values (newest first in GetPCRHistory)
	if len(pcrHist) >= 2 {
		oldest := pcrHist[len(pcrHist)-1]
		if res.OIPCR > oldest+0.05 {
			res.PCRTrend = "rising"
		} else if res.OIPCR < oldest-0.05 {
			res.PCRTrend = "falling"
		}
	}

	// OI buildup vs previous DB snapshot
	if len(prevSnap) > 0 {
		var prevOI int
		var prevLTP, curLTP float64
		for _, p := range prevSnap {
			prevOI += p.OI
			prevLTP += p.LTP
		}
		for _, q := range quotes {
			curLTP += q.LTP
		}
		oiDiff := (res.TotalCallOI + res.TotalPutOI) - prevOI
		pxDiff := curLTP - prevLTP
		switch {
		case oiDiff >= 0 && pxDiff >= 0:
			res.Buildup = "long_buildup"
		case oiDiff >= 0 && pxDiff < 0:
			res.Buildup = "short_buildup"
		case oiDiff < 0 && pxDiff < 0:
			res.Buildup = "long_unwinding"
		default:
			res.Buildup = "short_covering"
		}
	}

	// Exact Week 1 Scoring Rules
	var score float64
	if res.MaxCallOIStrike > spot {
		score += 0.15
	}
	if res.MaxPutOIStrike > 0 && res.MaxPutOIStrike < spot {
		score += 0.15
	}
	switch res.Buildup {
	case "long_buildup":
		score += 0.30
	case "short_buildup":
		score -= 0.30
	}
	if res.OIPCR > 1.2 {
		score += 0.25
	} else if res.OIPCR > 0 && res.OIPCR < 0.7 {
		score -= 0.25
	}
	if res.PCRTrend == "rising" {
		score += 0.10
	}
	if res.IVPercentile > 80 {
		score -= 0.20
	} else if res.IVPercentile > 0 && res.IVPercentile < 20 {
		score += 0.10
	}
	if res.IVSkew > 0 {
		score -= 0.10
	}
	if res.MaxPain > 0 {
		if spot < res.MaxPain {
			score += 0.15
		} else if spot > res.MaxPain {
			score -= 0.15
		}
	}

	res.Score = math.Round(score*1000) / 1000
	res.Direction = "neutral"
	if res.Score > 0.2 {
		res.Direction = "bullish"
	} else if res.Score < -0.2 {
		res.Direction = "bearish"
	}
	res.Confidence = math.Round(math.Min(math.Abs(res.Score), 1.0)*1000) / 1000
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

// LotSizeForSymbol returns 15 for BANKNIFTY and 75 for NIFTY.
func LotSizeForSymbol(symbol string) int {
	if strings.EqualFold(symbol, "BANKNIFTY") {
		return 15
	}
	return 75
}

// BuildOptionsSnapshot constructs an enriched OptionsSnapshotRow with bid/ask/spread/lot_size/token.
func BuildOptionsSnapshot(symbol string, expDate time.Time, oq clients.OptionQuote) storage.OptionsSnapshotRow {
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
		LotSize:    LotSizeForSymbol(symbol),
		Token:      oq.Token,
	}
}

// BuildOptionsSignal constructs a CE/PE/WAIT OptionsSignal with strike selection, premium, 30% SL, and top 3 reasons.
func BuildOptionsSignal(symbol string, spot float64, expiry time.Time, quotes []clients.OptionQuote, an OptionsAnalysis) storage.OptionsSignal {
	direction := "WAIT"
	if an.Confidence >= 0.3 {
		if an.Score > 0 {
			direction = "CE"
		} else if an.Score < 0 {
			direction = "PE"
		}
	}

	lotSize := LotSizeForSymbol(symbol)
	selectedStrike := 0.0
	premium := 0.0

	if direction == "CE" || direction == "PE" {
		bestDist := math.Inf(1)
		// First pass: ATM or 1-step OTM in signal direction
		for _, q := range quotes {
			if q.OptionType != direction {
				continue
			}
			if direction == "CE" && q.Strike < spot {
				continue
			}
			if direction == "PE" && q.Strike > spot {
				continue
			}
			d := math.Abs(q.Strike - spot)
			if d < bestDist {
				bestDist = d
				selectedStrike = q.Strike
				premium = q.LTP
			}
		}
		// Fallback to closest strike of matching type
		if selectedStrike == 0 {
			for _, q := range quotes {
				if q.OptionType != direction {
					continue
				}
				d := math.Abs(q.Strike - spot)
				if d < bestDist {
					bestDist = d
					selectedStrike = q.Strike
					premium = q.LTP
				}
			}
		}
	}

	// Top 3 scoring factors by magnitude
	type factor struct {
		name   string
		weight float64
	}
	var factors []factor
	switch an.Buildup {
	case "long_buildup":
		factors = append(factors, factor{"long_buildup", 0.30})
	case "short_buildup":
		factors = append(factors, factor{"short_buildup", 0.30})
	}
	if an.OIPCR > 1.2 {
		factors = append(factors, factor{"PCR_oversold", 0.25})
	} else if an.OIPCR > 0 && an.OIPCR < 0.7 {
		factors = append(factors, factor{"PCR_overbought", 0.25})
	}
	if an.IVPercentile > 80 {
		factors = append(factors, factor{"IV_extreme", 0.20})
	} else if an.IVPercentile > 0 && an.IVPercentile < 20 {
		factors = append(factors, factor{"IV_low", 0.10})
	}
	if an.MaxPain > 0 {
		if spot < an.MaxPain {
			factors = append(factors, factor{"max_pain_above_spot", 0.15})
		} else if spot > an.MaxPain {
			factors = append(factors, factor{"max_pain_below_spot", 0.15})
		}
	}
	if an.MaxCallOIStrike > spot {
		factors = append(factors, factor{"call_wall_above_spot", 0.15})
	}
	if an.MaxPutOIStrike > 0 && an.MaxPutOIStrike < spot {
		factors = append(factors, factor{"put_wall_below_spot", 0.15})
	}
	if an.PCRTrend == "rising" {
		factors = append(factors, factor{"PCR_rising", 0.10})
	}
	if an.IVSkew > 0 {
		factors = append(factors, factor{"IV_skew_positive", 0.10})
	}

	sort.Slice(factors, func(i, j int) bool { return factors[i].weight > factors[j].weight })
	if len(factors) > 3 {
		factors = factors[:3]
	}
	names := make([]string, len(factors))
	for i, f := range factors {
		names[i] = f.name
	}
	reason := strings.Join(names, ", ")
	if direction == "WAIT" && reason == "" {
		reason = "insufficient confluence"
	}

	stopLoss := math.Round(premium*0.7*100) / 100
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
		Context: map[string]interface{}{
			"pcr":      an.OIPCR,
			"max_pain": an.MaxPain,
			"iv_pct":   an.IVPercentile,
			"buildup":  an.Buildup,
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
			expiry, tokens = a.nfoMaster.GetATMOptionTokens(ctx, sym, q.LTP, 5)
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

		var prevSnap []storage.OptionsSnapshotRow
		var pcrHist, ivHist []float64
		expDate, parseErr := time.Parse("2006-01-02", expiry)
		if parseErr != nil {
			expDate = now
		}
		if a.store != nil {
			prevSnap, _ = a.store.GetLatestOptionsSnapshot(ctx, sym)
			pcrHist, _ = a.store.GetPCRHistory(ctx, sym, 5)
			ivHist, _ = a.store.GetHistoricalIVSeries(ctx, sym, 100)
			liveIV, _ := a.store.GetIVHistory(ctx, sym, 20)
			ivHist = append(ivHist, liveIV...)
			for _, oq := range quotes {
				_, _ = a.store.InsertOptionsSnapshot(ctx, BuildOptionsSnapshot(sym, expDate, oq))
			}
		}

		an := AnalyzeOptionsChain(sym, q.LTP, quotes, prevSnap, pcrHist, ivHist)
		analyses[sym] = an
		sig := Signal{
			Type:      "options_analysis",
			Symbol:    sym,
			Direction: an.Direction,
			Strength:  an.Confidence,
		}
		signals = append(signals, sig)

		if a.store != nil {
			dataMap := map[string]interface{}{
				"spot":               an.Spot,
				"oi_pcr":             an.OIPCR,
				"volume_pcr":         an.VolumePCR,
				"atm_iv":             an.ATMIV,
				"iv_skew":            an.IVSkew,
				"iv_percentile":      an.IVPercentile,
				"max_pain":           an.MaxPain,
				"max_call_oi_strike": an.MaxCallOIStrike,
				"max_put_oi_strike":  an.MaxPutOIStrike,
				"buildup":            an.Buildup,
				"score":              an.Score,
			}
			_, _ = a.store.InsertReport(ctx, a.Name(), "options_analysis", sym, dataMap, an.Confidence)
			_, _ = a.store.InsertSignal(ctx, a.Name(), sig.Type, sig.Symbol, sig.Direction, sig.Strength, dataMap)
			optSig := BuildOptionsSignal(sym, q.LTP, expDate, quotes, an)
			_, _ = a.store.InsertOptionsSignal(ctx, optSig)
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
		Data:       map[string]interface{}{"analyses": analyses},
		Signals:    signals,
		Confidence: conf,
		Timestamp:  now,
	}, nil
}
