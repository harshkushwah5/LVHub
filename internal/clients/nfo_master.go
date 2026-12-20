package clients

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
)

const angelScripMasterURL = "https://margincalculator.angelbroking.com/OpenAPI_File/files/OpenAPIScripMaster.json"

// NFOTokenMeta holds parsed NFO option contract metadata from Angel's scrip master.
type NFOTokenMeta struct {
	Token      string  `json:"token"`
	Symbol     string  `json:"symbol"`
	Name       string  `json:"name"`
	Expiry     string  `json:"expiry"` // YYYY-MM-DD
	Strike     float64 `json:"strike"`
	OptionType string  `json:"option_type"` // CE or PE
	LotSize    int     `json:"lot_size"`    // contract lot size from the scrip master; 0 = unknown
}

// NFOMaster caches NFO OPTIDX contracts for NIFTY and BANKNIFTY.
type NFOMaster struct {
	cachePath string
	url       string
	mu        sync.Mutex
	entries   []NFOTokenMeta
	loadedAt  time.Time
}

// NewNFOMaster creates an NFOMaster backed by cachePath (default data/nfo_scrip_master.json).
func NewNFOMaster(cachePath string) *NFOMaster {
	if cachePath == "" {
		cachePath = filepath.Join("data", "nfo_scrip_master.json")
	}
	return &NFOMaster{cachePath: cachePath, url: angelScripMasterURL}
}

// flexInt decodes a JSON number or a numeric string ("65"), as the scrip master stores lotsize as a string.
type flexInt int

func (f *flexInt) UnmarshalJSON(b []byte) error {
	s := strings.Trim(strings.TrimSpace(string(b)), `"`)
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		*f = 0
		return nil
	}
	*f = flexInt(int(v))
	return nil
}

// cacheIsStale reports a cache written before lot sizes were stored (any entry with LotSize == 0).
func cacheIsStale(entries []NFOTokenMeta) bool {
	for _, e := range entries {
		if e.LotSize <= 0 {
			return true
		}
	}
	return false
}

func (m *NFOMaster) ensureLoaded(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if len(m.entries) > 0 && time.Since(m.loadedAt) < 12*time.Hour {
		return nil
	}

	if info, err := os.Stat(m.cachePath); err == nil && time.Since(info.ModTime()) < 12*time.Hour {
		if raw, rErr := os.ReadFile(m.cachePath); rErr == nil {
			var cached []NFOTokenMeta
			// A cache without lot sizes is stale: fall through and reload from the master.
			if json.Unmarshal(raw, &cached) == nil && len(cached) > 0 && !cacheIsStale(cached) {
				m.entries = cached
				m.loadedAt = info.ModTime()
				return nil
			}
		}
	}

	url := m.url
	if url == "" {
		url = angelScripMasterURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	httpClient := &http.Client{Timeout: 30 * time.Second}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close() // response already read: nothing to do if Close fails
	if resp.StatusCode >= 400 {
		return fmt.Errorf("scrip master HTTP %d", resp.StatusCode)
	}

	var rawEntries []struct {
		Token          string  `json:"token"`
		Symbol         string  `json:"symbol"`
		Name           string  `json:"name"`
		Expiry         string  `json:"expiry"`
		Strike         string  `json:"strike"`
		InstrumentType string  `json:"instrumenttype"`
		ExchSeg        string  `json:"exch_seg"`
		LotSize        flexInt `json:"lotsize"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rawEntries); err != nil {
		return err
	}

	filtered := make([]NFOTokenMeta, 0, 2000)
	for _, r := range rawEntries {
		if r.ExchSeg != "NFO" || r.InstrumentType != "OPTIDX" {
			continue
		}
		if r.Name != "NIFTY" && r.Name != "BANKNIFTY" {
			continue
		}
		expTime, err := time.Parse("02Jan2006", strings.ToUpper(strings.TrimSpace(r.Expiry)))
		if err != nil {
			continue
		}
		strikeVal, err := strconv.ParseFloat(strings.TrimSpace(r.Strike), 64)
		if err != nil || strikeVal <= 0 {
			continue
		}
		// Angel scrip master stores strike * 100
		if strikeVal > 100000 {
			strikeVal = strikeVal / 100.0
		}
		optType := ""
		if strings.HasSuffix(r.Symbol, "CE") {
			optType = "CE"
		} else if strings.HasSuffix(r.Symbol, "PE") {
			optType = "PE"
		} else {
			continue
		}
		filtered = append(filtered, NFOTokenMeta{
			Token:      r.Token,
			Symbol:     r.Symbol,
			Name:       r.Name,
			Expiry:     expTime.Format("2006-01-02"),
			Strike:     strikeVal,
			OptionType: optType,
			LotSize:    int(r.LotSize),
		})
	}
	if len(filtered) == 0 {
		return fmt.Errorf("no NFO OPTIDX entries found in scrip master")
	}

	if err := os.MkdirAll(filepath.Dir(m.cachePath), 0o755); err == nil {
		if data, mErr := json.Marshal(filtered); mErr == nil {
			if err := os.WriteFile(m.cachePath, data, 0o644); err != nil {
				log.Warn().Err(err).Msg("nfo master cache write failed")
			}
		}
	}
	m.entries = filtered
	m.loadedAt = time.Now()
	return nil
}

// GetATMOptionTokens returns the nearest upcoming expiry and up to (2*strikesEachSide+1)*2 CE/PE tokens around spot.
func (m *NFOMaster) GetATMOptionTokens(ctx context.Context, symbol string, spot float64, strikesEachSide int) (string, []string) {
	if err := m.ensureLoaded(ctx); err != nil {
		return "", nil
	}
	ist := time.FixedZone("IST", 5*3600+30*60)
	today := time.Now().In(ist).Format("2006-01-02")

	m.mu.Lock()
	entries := m.entries
	m.mu.Unlock()

	nearestExp := ""
	for _, e := range entries {
		if e.Name != symbol || e.Expiry < today {
			continue
		}
		if nearestExp == "" || e.Expiry < nearestExp {
			nearestExp = e.Expiry
		}
	}
	if nearestExp == "" {
		return "", nil
	}

	strikeSet := make(map[float64]struct{})
	byStrike := make(map[float64][]string)
	for _, e := range entries {
		if e.Name == symbol && e.Expiry == nearestExp {
			strikeSet[e.Strike] = struct{}{}
			byStrike[e.Strike] = append(byStrike[e.Strike], e.Token)
		}
	}

	strikes := make([]float64, 0, len(strikeSet))
	for s := range strikeSet {
		strikes = append(strikes, s)
	}
	sort.Float64s(strikes)
	if len(strikes) == 0 {
		return "", nil
	}

	atmIdx := 0
	bestDiff := math.MaxFloat64
	for i, s := range strikes {
		if d := math.Abs(s - spot); d < bestDiff {
			bestDiff = d
			atmIdx = i
		}
	}

	start := atmIdx - strikesEachSide
	if start < 0 {
		start = 0
	}
	end := atmIdx + strikesEachSide + 1
	if end > len(strikes) {
		end = len(strikes)
	}

	var tokens []string
	for _, s := range strikes[start:end] {
		tokens = append(tokens, byStrike[s]...)
	}
	return nearestExp, tokens
}

// LotSize returns the lot size of symbol's nearest unexpired contract from the scrip master, or 0 if unknown.
func (m *NFOMaster) LotSize(ctx context.Context, symbol string) int {
	if err := m.ensureLoaded(ctx); err != nil {
		return 0
	}
	ist := time.FixedZone("IST", 5*3600+30*60)
	today := time.Now().In(ist).Format("2006-01-02")

	m.mu.Lock()
	entries := m.entries
	m.mu.Unlock()

	nearestExp := ""
	lot := 0
	for _, e := range entries {
		if e.Name != symbol || e.Expiry < today || e.LotSize <= 0 {
			continue
		}
		if nearestExp == "" || e.Expiry < nearestExp {
			nearestExp = e.Expiry
			lot = e.LotSize
		}
	}
	return lot
}
