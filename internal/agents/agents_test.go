package agents

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/clients"
)

type mockMarketProvider struct{}

func (m *mockMarketProvider) GetQuote(ctx context.Context, exchange, symbol, token string) (*clients.Quote, error) {
	ltp := 24800.0
	if symbol == "India VIX" {
		ltp = 14.5
	}
	return &clients.Quote{SymbolToken: token, TradingSymbol: symbol, LTP: ltp}, nil
}

func (m *mockMarketProvider) GetHistoricalCandles(ctx context.Context, exchange, symbol, token, interval string, from, to time.Time) ([]clients.Candle, error) {
	out := make([]clients.Candle, 0, 30)
	base := time.Date(2026, 12, 1, 9, 15, 0, 0, time.UTC)
	for i := 0; i < 30; i++ {
		px := 24000.0 + float64(i)*15.0
		out = append(out, clients.Candle{
			Timestamp: base.Add(time.Duration(i) * 5 * time.Minute),
			Open:      px - 5,
			High:      px + 20,
			Low:       px - 10,
			Close:     px,
			Volume:    10000,
		})
	}
	return out, nil
}

func (m *mockMarketProvider) GetOptionChain(ctx context.Context, symbol, expiry string, tokens []string) ([]clients.OptionQuote, error) {
	return []clients.OptionQuote{
		{Symbol: symbol, Strike: 24400, OptionType: "PE", OI: 300000, IV: 13.0, LTP: 90},
		{Symbol: symbol, Strike: 24600, OptionType: "CE", OI: 200000, IV: 14.0, LTP: 110},
	}, nil
}

func TestClassifyRegimeAndVIXTable(t *testing.T) {
	tests := []struct {
		name     string
		price    float64
		ema      float64
		expected string
	}{
		{"bullish", 24500, 24000, "bullish"},
		{"bearish", 23500, 24000, "bearish"},
		{"sideways", 24020, 24000, "neutral"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, dir, _ := ClassifyRegime(tc.price, tc.ema)
			assert.Equal(t, tc.expected, dir)
		})
	}
	assert.Equal(t, "low", ClassifyVIX(11.5))
	assert.Equal(t, "normal", ClassifyVIX(15.0))
	assert.Equal(t, "elevated", ClassifyVIX(21.0))
	assert.Equal(t, "high", ClassifyVIX(27.0))
}

func TestMarketTrendAndStrategyAgents(t *testing.T) {
	prov := &mockMarketProvider{}
	mt := NewMarketTrendAgent(prov, nil)
	rep, err := mt.Run(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "market_trend", rep.Agent)
	assert.Equal(t, "bullish", rep.Signals[0].Direction)

	st := NewStrategyTesterAgent(prov, nil, nil, "NIFTY")
	srep, err := st.Run(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "strategy_tester", srep.Agent)
	assert.NotEmpty(t, srep.Signals)
}

func TestOptionsChainScoringKnownInputs(t *testing.T) {
	quotes := []clients.OptionQuote{
		{Symbol: "NIFTY", Strike: 24400, OptionType: "CE", OI: 100, IV: 12.0, LTP: 150},
		{Symbol: "NIFTY", Strike: 24400, OptionType: "PE", OI: 500, IV: 14.0, LTP: 50},
		{Symbol: "NIFTY", Strike: 24500, OptionType: "CE", OI: 400, IV: 12.0, LTP: 90},
		{Symbol: "NIFTY", Strike: 24500, OptionType: "PE", OI: 400, IV: 14.0, LTP: 90},
		{Symbol: "NIFTY", Strike: 24600, OptionType: "CE", OI: 600, IV: 12.0, LTP: 50},
		{Symbol: "NIFTY", Strike: 24600, OptionType: "PE", OI: 100, IV: 14.0, LTP: 150},
	}
	assert.Equal(t, 24500.0, ComputeMaxPain(quotes))

	an := AnalyzeOptionsChain("NIFTY", 24450.0, quotes, nil, []float64{1.2, 0.8}, []float64{18, 20, 22})
	assert.Equal(t, 24600.0, an.MaxCallOIStrike)
	assert.Equal(t, 24400.0, an.MaxPutOIStrike)
	assert.Equal(t, "bullish", an.Direction)
	assert.Greater(t, an.Confidence, 0.2)
}

type mockNewsProvider struct{}

func (m *mockNewsProvider) NewsSearch(ctx context.Context, query string, days int) ([]clients.TavilyResult, error) {
	return []clients.TavilyResult{
		{Title: "NIFTY rally continues on strong FII inflows", Content: "Markets surge to record high", URL: "https://example.com/1"},
		{Title: "Banking stocks gain on upbeat outlook", Content: "Positive growth momentum", URL: "https://example.com/2"},
	}, nil
}

type errOpenAICompleter struct{}

func (e *errOpenAICompleter) ChatCompletionJSON(ctx context.Context, system, user string, resultPtr any) error {
	return fmt.Errorf("openai HTTP 429: credit_balance_exhausted")
}

func TestNewsSentimentKeywordFallback(t *testing.T) {
	ns := NewNewsSentimentAgent(&mockNewsProvider{}, &errOpenAICompleter{}, nil)
	rep, err := ns.Run(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "news_sentiment", rep.Agent)
	assert.Equal(t, "bullish", rep.Signals[0].Direction)
	assert.Equal(t, true, rep.Data["fallback"])
}
