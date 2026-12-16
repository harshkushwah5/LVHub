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
	defer resp.Body.Close()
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
