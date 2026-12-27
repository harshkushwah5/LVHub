package clients

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/harshkushwah5/LVHub/internal/circuit"
)

// OpenAIClient wraps gpt-4o-mini chat completions with a circuit breaker.
type OpenAIClient struct {
	apiKey     string
	model      string
	baseURL    string
	httpClient *http.Client
	breaker    *circuit.Breaker
	calls      dailyCallCounter
}

// CallsOn returns the number of outbound OpenAI HTTP calls made on the given IST date.
func (c *OpenAIClient) CallsOn(date time.Time) int {
	if c == nil {
		return 0
	}
	return c.calls.countOn(date)
}

// NewOpenAIClient creates an OpenAIClient (default gpt-4o-mini).
func NewOpenAIClient(apiKey, model, baseURL string, httpClient *http.Client) *OpenAIClient {
	if model == "" {
		model = "gpt-4o-mini"
	}
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	return &OpenAIClient{
		apiKey:     apiKey,
		model:      model,
		baseURL:    baseURL,
		httpClient: httpClient,
		breaker:    circuit.NewBreaker(5, 30*time.Second),
	}
}

// ChatCompletion executes a chat completion and returns the assistant message content.
func (c *OpenAIClient) ChatCompletion(ctx context.Context, system, user string) (string, error) {
	if c.apiKey == "" {
		return "", fmt.Errorf("openai API key not configured")
	}
	payload := map[string]any{
		"model":       c.model,
		"temperature": 0.2,
		"messages": []map[string]string{
			{"role": "system", "content": system},
			{"role": "user", "content": user},
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	var outText string
	err = c.breaker.Execute(ctx, func(callCtx context.Context) error {
		req, err := http.NewRequestWithContext(callCtx, http.MethodPost, c.baseURL+"/chat/completions", bytes.NewReader(raw))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
		c.calls.inc(time.Now())
		resp, err := c.httpClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close() // response already read: nothing to do if Close fails
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			return err
		}
		if resp.StatusCode >= 400 {
			return fmt.Errorf("openai HTTP %d: %s", resp.StatusCode, string(b))
		}
		var parsed struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if err := json.Unmarshal(b, &parsed); err != nil {
			return err
		}
		if len(parsed.Choices) == 0 {
			return fmt.Errorf("openai returned empty choices")
		}
		outText = strings.TrimSpace(parsed.Choices[0].Message.Content)
		return nil
	})
	return outText, err
}

// ChatCompletionJSON calls ChatCompletion and decodes the JSON response into resultPtr.
func (c *OpenAIClient) ChatCompletionJSON(ctx context.Context, system, user string, resultPtr any) error {
	content, err := c.ChatCompletion(ctx, system, user)
	if err != nil {
		return err
	}
	cleaned := strings.TrimSpace(content)
	cleaned = strings.TrimPrefix(cleaned, "```json")
	cleaned = strings.TrimPrefix(cleaned, "```")
	cleaned = strings.TrimSuffix(cleaned, "```")
	cleaned = strings.TrimSpace(cleaned)
	return json.Unmarshal([]byte(cleaned), resultPtr)
}
