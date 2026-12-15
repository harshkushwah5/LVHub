package agents

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// NewsProvider abstracts Tavily news search.
type NewsProvider interface {
	NewsSearch(ctx context.Context, query string, days int) ([]clients.TavilyResult, error)
}

// JSONCompleter abstracts OpenAI JSON completion.
type JSONCompleter interface {
	ChatCompletionJSON(ctx context.Context, system, user string, resultPtr any) error
}

// OpenAISentimentPayload matches the JSON structure returned by OpenAI.
type OpenAISentimentPayload struct {
	OverallSentiment float64  `json:"overall_sentiment"`
	KeyThemes        []string `json:"key_themes"`
	RiskEvents       []string `json:"risk_events"`
	BullishFactors   []string `json:"bullish_factors"`
	BearishFactors   []string `json:"bearish_factors"`
}

// NewsSentimentAgent fetches Indian market news via Tavily and scores sentiment via OpenAI.
type NewsSentimentAgent struct {
	news   NewsProvider
	openai JSONCompleter
	store  *storage.Store
}

// NewNewsSentimentAgent creates a NewsSentimentAgent.
func NewNewsSentimentAgent(news NewsProvider, openai JSONCompleter, store *storage.Store) *NewsSentimentAgent {
	return &NewsSentimentAgent{news: news, openai: openai, store: store}
}

// Name returns the agent identifier.
func (a *NewsSentimentAgent) Name() string { return "news_sentiment" }

// Run searches NSE/NIFTY news, summarizes via OpenAI, and persists report & sentiment signal.
func (a *NewsSentimentAgent) Run(ctx context.Context) (*AgentReport, error) {
	now := time.Now().UTC()
	queries := []string{"NSE India stock market today", "NIFTY Bank NIFTY outlook"}
	seen := make(map[string]bool)
	var articles []clients.TavilyResult

	for _, q := range queries {
		res, err := a.news.NewsSearch(ctx, q, 1)
		if err != nil {
			continue
		}
		for _, r := range res {
			if r.URL != "" && seen[r.URL] {
				continue
			}
			if r.URL != "" {
				seen[r.URL] = true
			}
			articles = append(articles, r)
			if len(articles) >= 8 {
				break
			}
		}
		if len(articles) >= 8 {
			break
		}
	}
	if len(articles) == 0 {
		return nil, fmt.Errorf("no news articles retrieved from tavily")
	}

	var sb strings.Builder
	for i, art := range articles {
		sb.WriteString(fmt.Sprintf("%d. %s — %s\n", i+1, art.Title, art.Content))
	}

	var parsed OpenAISentimentPayload
	sysPrompt := `Analyze these Indian market news headlines. Return ONLY JSON with keys: "overall_sentiment" (float -1..1), "key_themes" ([]string), "risk_events" ([]string), "bullish_factors" ([]string), "bearish_factors" ([]string).`
	if err := a.openai.ChatCompletionJSON(ctx, sysPrompt, sb.String(), &parsed); err != nil {
		return nil, fmt.Errorf("openai sentiment analysis failed: %w", err)
	}

	dir := "neutral"
	if parsed.OverallSentiment > 0.2 {
		dir = "bullish"
	} else if parsed.OverallSentiment < -0.2 {
		dir = "bearish"
	}
	strength := math.Min(1.0, math.Abs(parsed.OverallSentiment))

	data := map[string]interface{}{
		"overall_sentiment": parsed.OverallSentiment,
		"key_themes":        parsed.KeyThemes,
		"risk_events":       parsed.RiskEvents,
		"bullish_factors":   parsed.BullishFactors,
		"bearish_factors":   parsed.BearishFactors,
		"article_count":     len(articles),
	}
	sig := Signal{
		Type:      "sentiment",
		Symbol:    "NIFTY",
		Direction: dir,
		Strength:  math.Round(strength*1000) / 1000,
	}
	rep := &AgentReport{
		Agent:      a.Name(),
		ReportType: "sentiment",
		Symbol:     "NIFTY",
		Data:       data,
		Signals:    []Signal{sig},
		Confidence: sig.Strength,
		Timestamp:  now,
	}

	if a.store != nil {
		_, _ = a.store.InsertReport(ctx, a.Name(), rep.ReportType, rep.Symbol, rep.Data, rep.Confidence)
		_, _ = a.store.InsertSignal(ctx, a.Name(), sig.Type, sig.Symbol, sig.Direction, sig.Strength, data)
	}
	return rep, nil
}
