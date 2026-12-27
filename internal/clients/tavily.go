package clients

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/harshkushwah5/LVHub/internal/ratelimit"
)

// TavilyResult represents one search/news item from Tavily.
type TavilyResult struct {
	Title         string  `json:"title"`
	URL           string  `json:"url"`
	Content       string  `json:"content"`
	Score         float64 `json:"score"`
	PublishedDate string  `json:"published_date,omitempty"`
}

// TavilyClient wraps POST https://api.tavily.com/search with 5 req/min rate limit.
type TavilyClient struct {
	apiKey     string
	baseURL    string
	httpClient *http.Client
	limiter    *ratelimit.Limiter
	calls      dailyCallCounter
}

// CallsOn returns the number of outbound Tavily HTTP calls made on the given IST date.
func (c *TavilyClient) CallsOn(date time.Time) int {
	if c == nil {
		return 0
	}
	return c.calls.countOn(date)
}

// NewTavilyClient creates a TavilyClient (5 req/min rate limiter).
func NewTavilyClient(apiKey, baseURL string, httpClient *http.Client) *TavilyClient {
	if baseURL == "" {
		baseURL = "https://api.tavily.com"
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	return &TavilyClient{
		apiKey:     apiKey,
		baseURL:    baseURL,
		httpClient: httpClient,
		limiter:    ratelimit.NewLimiter(5, 5.0/60.0),
	}
}

// Search performs a web search query on Tavily.
func (c *TavilyClient) Search(ctx context.Context, query string, maxResults int) ([]TavilyResult, error) {
	if maxResults <= 0 {
		maxResults = 5
	}
	return c.doSearch(ctx, map[string]any{
		"api_key":        c.apiKey,
		"query":          query,
		"max_results":    maxResults,
		"search_depth":   "basic",
		"include_answer": true,
	})
}

// NewsSearch performs a Tavily news search (topic="news") over the past `days` days.
func (c *TavilyClient) NewsSearch(ctx context.Context, query string, days int) ([]TavilyResult, error) {
	if days <= 0 {
		days = 1
	}
	return c.doSearch(ctx, map[string]any{
		"api_key":      c.apiKey,
		"query":        query,
		"topic":        "news",
		"days":         days,
		"max_results":  8,
		"search_depth": "basic",
	})
}

func (c *TavilyClient) doSearch(ctx context.Context, payload map[string]any) ([]TavilyResult, error) {
	if c.apiKey == "" {
		return nil, fmt.Errorf("tavily API key not configured")
	}
	if err := c.limiter.Wait(ctx); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/search", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	c.calls.inc(time.Now())
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close() // response already read: nothing to do if Close fails
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("tavily HTTP %d: %s", resp.StatusCode, string(b))
	}
	var parsed struct {
		Results []TavilyResult `json:"results"`
	}
	if err := json.Unmarshal(b, &parsed); err != nil {
		return nil, err
	}
	return parsed.Results, nil
}
