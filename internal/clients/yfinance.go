package clients

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

var yahooSymbolMap = map[string]string{
	"NIFTY":      "^NSEI",
	"NIFTY 50":   "^NSEI",
	"BANKNIFTY":  "^NSEBANK",
	"NIFTY BANK": "^NSEBANK",
	"INDIAVIX":   "^INDIAVIX",
	"INDIA VIX":  "^INDIAVIX",
}

// YahooClient fetches fallback spot quotes from Yahoo Finance chart API when Angel One is unreachable.
type YahooClient struct {
	baseURL    string
	httpClient *http.Client
}

// NewYahooClient constructs a YahooClient.
func NewYahooClient(baseURL string, httpClient *http.Client) *YahooClient {
	if baseURL == "" {
		baseURL = "https://query1.finance.yahoo.com"
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 8 * time.Second}
	}
	return &YahooClient{baseURL: strings.TrimRight(baseURL, "/"), httpClient: httpClient}
}

// GetQuote fetches the latest regularMarketPrice from Yahoo Finance for a known index symbol.
func (y *YahooClient) GetQuote(ctx context.Context, symbol, token string) (*Quote, error) {
	ySym, ok := yahooSymbolMap[strings.ToUpper(strings.TrimSpace(symbol))]
	if !ok {
		return nil, fmt.Errorf("no yahoo mapping for %s", symbol)
	}
	url := fmt.Sprintf("%s/v8/finance/chart/%s?interval=1m&range=1d", y.baseURL, ySym)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 LVHub/1.0")

	resp, err := y.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close() // response already read: nothing to do if Close fails
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("yahoo HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Chart struct {
			Result []struct {
				Meta struct {
					RegularMarketPrice float64 `json:"regularMarketPrice"`
					PreviousClose      float64 `json:"chartPreviousClose"`
				} `json:"meta"`
			} `json:"result"`
		} `json:"chart"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}
	if len(parsed.Chart.Result) == 0 || parsed.Chart.Result[0].Meta.RegularMarketPrice <= 0 {
		return nil, fmt.Errorf("empty yahoo quote for %s", ySym)
	}
	px := parsed.Chart.Result[0].Meta.RegularMarketPrice
	return &Quote{
		Exchange:      "NSE",
		TradingSymbol: symbol,
		SymbolToken:   token,
		LTP:           px,
		Close:         parsed.Chart.Result[0].Meta.PreviousClose,
	}, nil
}

// GetDailyCandles fetches ~3 months of daily OHLCV candles from Yahoo Finance for a known index symbol.
func (y *YahooClient) GetDailyCandles(ctx context.Context, symbol string) ([]Candle, error) {
	ySym, ok := yahooSymbolMap[strings.ToUpper(strings.TrimSpace(symbol))]
	if !ok {
		return nil, fmt.Errorf("no yahoo mapping for %s", symbol)
	}
	url := fmt.Sprintf("%s/v8/finance/chart/%s?interval=1d&range=3mo", y.baseURL, ySym)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 LVHub/1.0")

	resp, err := y.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close() // response already read: nothing to do if Close fails
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("yahoo HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Chart struct {
			Result []struct {
				Timestamp  []int64 `json:"timestamp"`
				Indicators struct {
					Quote []struct {
						Open   []*float64 `json:"open"`
						High   []*float64 `json:"high"`
						Low    []*float64 `json:"low"`
						Close  []*float64 `json:"close"`
						Volume []*int64   `json:"volume"`
					} `json:"quote"`
				} `json:"indicators"`
			} `json:"result"`
		} `json:"chart"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}
	if len(parsed.Chart.Result) == 0 || len(parsed.Chart.Result[0].Indicators.Quote) == 0 {
		return nil, fmt.Errorf("empty yahoo candles for %s", ySym)
	}
	res := parsed.Chart.Result[0]
	q := res.Indicators.Quote[0]
	candles := make([]Candle, 0, len(res.Timestamp))
	for i, ts := range res.Timestamp {
		if i >= len(q.Close) || q.Close[i] == nil || *q.Close[i] <= 0 {
			continue
		}
		c := Candle{
			Timestamp: time.Unix(ts, 0).UTC(),
			Close:     *q.Close[i],
		}
		if i < len(q.Open) && q.Open[i] != nil {
			c.Open = *q.Open[i]
		}
		if i < len(q.High) && q.High[i] != nil {
			c.High = *q.High[i]
		}
		if i < len(q.Low) && q.Low[i] != nil {
			c.Low = *q.Low[i]
		}
		if i < len(q.Volume) && q.Volume[i] != nil {
			c.Volume = *q.Volume[i]
		}
		candles = append(candles, c)
	}
	if len(candles) == 0 {
		return nil, fmt.Errorf("no valid yahoo candles for %s", ySym)
	}
	return candles, nil
}
