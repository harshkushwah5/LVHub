package clients

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pquerna/otp/totp"

	"github.com/harshkushwah5/LVHub/internal/circuit"
	"github.com/harshkushwah5/LVHub/internal/ratelimit"
)

// Candle represents a single OHLCV bar from Angel One.
type Candle struct {
	Timestamp time.Time `json:"timestamp"`
	Open      float64   `json:"open"`
	High      float64   `json:"high"`
	Low       float64   `json:"low"`
	Close     float64   `json:"close"`
	Volume    int64     `json:"volume"`
}

// Quote represents a live quote from Angel One.
type Quote struct {
	Exchange      string  `json:"exchange"`
	TradingSymbol string  `json:"trading_symbol"`
	SymbolToken   string  `json:"symbol_token"`
	LTP           float64 `json:"ltp"`
	Open          float64 `json:"open"`
	High          float64 `json:"high"`
	Low           float64 `json:"low"`
	Close         float64 `json:"close"`
}

// OptionQuote represents one strike quote in an options chain.
type OptionQuote struct {
	Symbol     string  `json:"symbol"`
	Expiry     string  `json:"expiry"`
	Strike     float64 `json:"strike"`
	OptionType string  `json:"option_type"` // CE or PE
	OI         int     `json:"oi"`
	Volume     int     `json:"volume"`
	IV         float64 `json:"iv"`
	LTP        float64 `json:"ltp"`
	ChangeOI   int     `json:"change_oi"`
	Bid        float64 `json:"bid"`
	Ask        float64 `json:"ask"`
	Token      string  `json:"token"`
}

// AngelSymbolTokens maps key NSE indices to Angel One symbol tokens.
var AngelSymbolTokens = map[string]string{
	"NIFTY":     "99926000",
	"BANKNIFTY": "99926009",
	"INDIAVIX":  "99926017",
}

// AngelClient wraps Angel One SmartAPI with 3 req/sec rate limit, circuit breaker, and 10s timeouts.
type AngelClient struct {
	apiKey     string
	clientCode string
	mpin       string
	totpSecret string
	baseURL    string
	httpClient *http.Client
	limiter    *ratelimit.Limiter
	breaker    *circuit.Breaker

	mu       sync.Mutex
	jwtToken string
}

// NewAngelClient creates an AngelClient with 3 req/sec rate limiter and 10s timeout.
func NewAngelClient(apiKey, clientCode, mpin, totpSecret, baseURL string, httpClient *http.Client) *AngelClient {
	if baseURL == "" {
		baseURL = "https://apiconnect.angelone.in"
	}
	if httpClient == nil {
		tr := &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: (&net.Dialer{
				Timeout:   5 * time.Second,
				KeepAlive: 15 * time.Second,
			}).DialContext,
			MaxIdleConns:        10,
			MaxIdleConnsPerHost: 4,
			IdleConnTimeout:     30 * time.Second,
			TLSHandshakeTimeout: 5 * time.Second,
			TLSNextProto:        make(map[string]func(authority string, c *tls.Conn) http.RoundTripper),
		}
		httpClient = &http.Client{Timeout: 10 * time.Second, Transport: tr}
	}
	return &AngelClient{
		apiKey:     apiKey,
		clientCode: clientCode,
		mpin:       mpin,
		totpSecret: totpSecret,
		baseURL:    baseURL,
		httpClient: httpClient,
		limiter:    ratelimit.NewLimiter(3, 3.0),
		breaker:    circuit.NewBreaker(5, 30*time.Second),
	}
}

// Login authenticates via TOTP and stores the JWT token.
func (c *AngelClient) Login(ctx context.Context) error {
	if c.apiKey == "" || c.clientCode == "" || c.mpin == "" || c.totpSecret == "" {
		return fmt.Errorf("angel credentials incomplete")
	}
	code, err := totp.GenerateCode(c.totpSecret, time.Now())
	if err != nil {
		return fmt.Errorf("generate totp: %w", err)
	}
	payload := map[string]string{
		"clientcode": c.clientCode,
		"password":   c.mpin,
		"totp":       code,
	}
	var resp struct {
		Status  bool   `json:"status"`
		Message string `json:"message"`
		Data    struct {
			JWTToken string `json:"jwtToken"`
		} `json:"data"`
	}
	if err := c.doPost(ctx, "/rest/auth/angelbroking/user/v1/loginByPassword", payload, false, &resp); err != nil {
		return err
	}
	if !resp.Status || resp.Data.JWTToken == "" {
		return fmt.Errorf("angel login failed: %s", resp.Message)
	}
	c.mu.Lock()
	c.jwtToken = resp.Data.JWTToken
	c.mu.Unlock()
	return nil
}

func (c *AngelClient) ensureLogin(ctx context.Context) error {
	c.mu.Lock()
	hasJWT := c.jwtToken != ""
	c.mu.Unlock()
	if !hasJWT {
		return c.Login(ctx)
	}
	return nil
}

// GetQuote fetches a live LTP/OHLC quote for a symbol.
func (c *AngelClient) GetQuote(ctx context.Context, exchange, symbol, token string) (*Quote, error) {
	if err := c.ensureLogin(ctx); err != nil {
		return nil, err
	}
	payload := map[string]string{
		"exchange":      exchange,
		"tradingsymbol": symbol,
		"symboltoken":   token,
	}
	var resp struct {
		Status  bool   `json:"status"`
		Message string `json:"message"`
		Data    struct {
			LTP   float64 `json:"ltp"`
			Open  float64 `json:"open"`
			High  float64 `json:"high"`
			Low   float64 `json:"low"`
			Close float64 `json:"close"`
		} `json:"data"`
	}
	if err := c.doPost(ctx, "/rest/secure/angelbroking/order/v1/getLtpData", payload, true, &resp); err != nil {
		return nil, err
	}
	if !resp.Status {
		return nil, fmt.Errorf("angel quote failed: %s", resp.Message)
	}
	return &Quote{
		Exchange:      exchange,
		TradingSymbol: symbol,
		SymbolToken:   token,
		LTP:           resp.Data.LTP,
		Open:          resp.Data.Open,
		High:          resp.Data.High,
		Low:           resp.Data.Low,
		Close:         resp.Data.Close,
	}, nil
}

// GetOptionChain fetches FULL market data quotes for the provided NFO option tokens.
func (c *AngelClient) GetOptionChain(ctx context.Context, symbol, expiry string, tokens []string) ([]OptionQuote, error) {
	if err := c.ensureLogin(ctx); err != nil {
		return nil, err
	}
	var out []OptionQuote
	for i := 0; i < len(tokens); i += 50 {
		end := i + 50
		if end > len(tokens) {
			end = len(tokens)
		}
		payload := map[string]any{
			"mode":           "FULL",
			"exchangeTokens": map[string][]string{"NFO": tokens[i:end]},
		}
		var resp struct {
			Status  bool   `json:"status"`
			Message string `json:"message"`
			Data    struct {
				Fetched []struct {
					SymbolToken   string  `json:"symbolToken"`
					TradingSymbol string  `json:"tradingSymbol"`
					LTP           float64 `json:"ltp"`
					OpnInterest   int     `json:"opnInterest"`
					TradeVolume   int     `json:"tradeVolume"`
					IV            float64 `json:"iv"`
					StrikePrice   float64 `json:"strikePrice"`
					OptionType    string  `json:"optionType"`
					ChangeOI      int     `json:"netChangeOpnInterest"`
					Depth         struct {
						Buy []struct {
							Price float64 `json:"price"`
						} `json:"buy"`
						Sell []struct {
							Price float64 `json:"price"`
						} `json:"sell"`
					} `json:"depth"`
				} `json:"fetched"`
			} `json:"data"`
		}
		if err := c.doPost(ctx, "/rest/secure/angelbroking/market/v1/quote/", payload, true, &resp); err != nil {
			return out, err
		}
		if !resp.Status {
			return out, fmt.Errorf("angel option chain failed: %s", resp.Message)
		}
		for _, q := range resp.Data.Fetched {
			var bid, ask float64
			if len(q.Depth.Buy) > 0 {
				bid = q.Depth.Buy[0].Price
			}
			if len(q.Depth.Sell) > 0 {
				ask = q.Depth.Sell[0].Price
			}
			strike := q.StrikePrice
			optType := q.OptionType
			if optType == "" || strike == 0 {
				pStrike, pType := parseOptionTradingSymbol(q.TradingSymbol)
				if optType == "" {
					optType = pType
				}
				if strike == 0 {
					strike = pStrike
				}
			}
			out = append(out, OptionQuote{
				Symbol:     symbol,
				Expiry:     expiry,
				Strike:     strike,
				OptionType: optType,
				OI:         q.OpnInterest,
				Volume:     q.TradeVolume,
				IV:         q.IV,
				LTP:        q.LTP,
				ChangeOI:   q.ChangeOI,
				Bid:        bid,
				Ask:        ask,
				Token:      q.SymbolToken,
			})
		}
	}
	return out, nil
}

// GetHistoricalCandles fetches OHLCV candles for a symbol and interval.
func (c *AngelClient) GetHistoricalCandles(ctx context.Context, exchange, symbol, token, interval string, from, to time.Time) ([]Candle, error) {
	if err := c.ensureLogin(ctx); err != nil {
		return nil, err
	}
	payload := map[string]string{
		"exchange":    exchange,
		"symboltoken": token,
		"interval":    interval,
		"fromdate":    from.Format("2006-01-02 15:04"),
		"todate":      to.Format("2006-01-02 15:04"),
	}
	var resp struct {
		Status  bool    `json:"status"`
		Message string  `json:"message"`
		Data    [][]any `json:"data"`
	}
	if err := c.doPost(ctx, "/rest/secure/angelbroking/historical/v1/getCandleData", payload, true, &resp); err != nil {
		return nil, err
	}
	if !resp.Status {
		return nil, fmt.Errorf("angel candles failed: %s", resp.Message)
	}
	candles := make([]Candle, 0, len(resp.Data))
	for _, row := range resp.Data {
		if len(row) < 6 {
			continue
		}
		tsStr, _ := row[0].(string)
		ts, err := time.Parse(time.RFC3339, tsStr)
		if err != nil {
			ts, _ = time.Parse("2006-01-02T15:04:05-07:00", tsStr) // last layout Angel uses; otherwise the zero time
		}
		candles = append(candles, Candle{
			Timestamp: ts,
			Open:      asFloat(row[1]),
			High:      asFloat(row[2]),
			Low:       asFloat(row[3]),
			Close:     asFloat(row[4]),
			Volume:    int64(asFloat(row[5])),
		})
	}
	return candles, nil
}

// ResetCircuit clears the circuit breaker's failure count and returns it to Closed state.
func (c *AngelClient) ResetCircuit() {
	if c.breaker != nil {
		c.breaker.Reset()
	}
}

// setDefaultHeaders attaches the identity headers Angel SmartAPI requires on every request (AB1012).
func (c *AngelClient) setDefaultHeaders(req *http.Request) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-UserType", "USER")
	req.Header.Set("X-SourceID", "WEB")
	req.Header.Set("X-ClientLocalIP", "127.0.0.1")
	req.Header.Set("X-ClientPublicIP", "127.0.0.1")
	req.Header.Set("X-MACAddress", "aa:bb:cc:dd:ee:ff")
	req.Header.Set("X-PrivateKey", c.apiKey)
}

func (c *AngelClient) doPost(ctx context.Context, path string, body any, withAuth bool, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return c.breaker.Execute(ctx, func(callCtx context.Context) error {
		if err := c.limiter.Wait(callCtx); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(callCtx, http.MethodPost, c.baseURL+path, bytes.NewReader(raw))
		if err != nil {
			return err
		}
		c.setDefaultHeaders(req)
		if withAuth {
			c.mu.Lock()
			jwt := c.jwtToken
			c.mu.Unlock()
			if jwt != "" {
				req.Header.Set("Authorization", "Bearer "+jwt)
			}
		}
		resp, err := c.httpClient.Do(req)
		if err != nil && isTransientNetErr(err) {
			if tr, ok := c.httpClient.Transport.(*http.Transport); ok {
				tr.CloseIdleConnections()
			}
			if retryReq, rErr := http.NewRequestWithContext(callCtx, http.MethodPost, c.baseURL+path, bytes.NewReader(raw)); rErr == nil {
				c.setDefaultHeaders(retryReq)
				retryReq.Header.Set("Connection", "close")
				if withAuth {
					c.mu.Lock()
					jwt := c.jwtToken
					c.mu.Unlock()
					if jwt != "" {
						retryReq.Header.Set("Authorization", "Bearer "+jwt)
					}
				}
				resp, err = c.httpClient.Do(retryReq)
			}
		}
		if err != nil {
			return err
		}
		defer resp.Body.Close() // response already read: nothing to do if Close fails
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			return err
		}
		if resp.StatusCode >= 400 {
			return fmt.Errorf("angel HTTP %d: %s", resp.StatusCode, string(b))
		}
		return json.Unmarshal(b, out)
	})
}

func asFloat(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	default:
		return 0
	}
}

func isTransientNetErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "wsarecv") ||
		strings.Contains(msg, "connection reset") ||
		strings.Contains(msg, "eof") ||
		strings.Contains(msg, "broken pipe")
}

// parseOptionTradingSymbol extracts strike and option type (CE/PE) from symbols like NIFTY24DEC2425500CE.
func parseOptionTradingSymbol(ts string) (float64, string) {
	ts = strings.ToUpper(strings.TrimSpace(ts))
	var optType string
	if strings.HasSuffix(ts, "CE") {
		optType = "CE"
		ts = strings.TrimSuffix(ts, "CE")
	} else if strings.HasSuffix(ts, "PE") {
		optType = "PE"
		ts = strings.TrimSuffix(ts, "PE")
	} else {
		return 0, ""
	}
	// Trailing 5 digits (or 4-6 digits) after the 2-digit year or month letters
	// Angel NFO format: <NAME><DD><MMM><YY><STRIKE><CE|PE>
	// Find last letter index (end of MMM) then skip 2 year digits.
	lastLetter := -1
	for i := 0; i < len(ts); i++ {
		if ts[i] >= 'A' && ts[i] <= 'Z' {
			lastLetter = i
		}
	}
	if lastLetter >= 0 && lastLetter+3 < len(ts) {
		if s, err := strconv.ParseFloat(ts[lastLetter+3:], 64); err == nil {
			return s, optType
		}
	}
	return 0, optType
}
