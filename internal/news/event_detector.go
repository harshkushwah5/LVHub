package news

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/clients"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// EventClassification matches the JSON returned by OpenAI for a news article.
type EventClassification struct {
	EventType       string   `json:"event_type"`
	ImpactScore     float64  `json:"impact_score"`
	AffectedSymbols []string `json:"affected_symbols"`
	Summary         string   `json:"summary"`
}

// EventCompleter abstracts OpenAI ChatCompletionJSON.
type EventCompleter interface {
	ChatCompletionJSON(ctx context.Context, system, user string, resultPtr any) error
}

// EventDetector classifies market news into RBI_POLICY, EARNINGS, GLOBAL_MACRO, SECTOR_NEWS, FII_DII_FLOW, REGULATORY.
type EventDetector struct {
	openai EventCompleter
	store  *storage.Store
	log    zerolog.Logger
}

// NewEventDetector constructs an EventDetector.
func NewEventDetector(openai EventCompleter, store *storage.Store, log zerolog.Logger) *EventDetector {
	return &EventDetector{openai: openai, store: store, log: log}
}

// Classify classifies a headline/summary via OpenAI (or keyword fallback) and persists to news_events.
func (ed *EventDetector) Classify(ctx context.Context, headline, summary, source string, publishedAt time.Time) (EventClassification, error) {
	var res EventClassification
	if ed.openai != nil {
		sys := `Classify this Indian market news. Return ONLY JSON: {"event_type": "RBI_POLICY|EARNINGS|GLOBAL_MACRO|SECTOR_NEWS|FII_DII_FLOW|REGULATORY", "impact_score": 1-10, "affected_symbols": ["NIFTY"], "summary": "one line"}`
		user := fmt.Sprintf("Headline: %s\nSummary: %s", headline, summary)
		_ = ed.openai.ChatCompletionJSON(ctx, sys, user, &res)
	}
	if res.EventType == "" {
		res = keywordClassify(headline + " " + summary)
	}

	if ed.store != nil {
		_ = ed.store.InsertNewsEvent(ctx, storage.NewsEvent{
			EventType:       res.EventType,
			Headline:        headline,
			ImpactScore:     res.ImpactScore,
			AffectedSymbols: res.AffectedSymbols,
			Source:          source,
			SourceWeight:    GetWeight(source),
			PublishedAt:     publishedAt,
		})
	}
	return res, nil
}

func keywordClassify(text string) EventClassification {
	l := strings.ToLower(text)
	switch {
	case strings.Contains(l, "rbi") || strings.Contains(l, "repo"):
		return EventClassification{EventType: "RBI_POLICY", ImpactScore: 8, AffectedSymbols: []string{"NIFTY", "BANKNIFTY"}}
	case strings.Contains(l, "fii") || strings.Contains(l, "dii"):
		return EventClassification{EventType: "FII_DII_FLOW", ImpactScore: 7, AffectedSymbols: []string{"NIFTY"}}
	case strings.Contains(l, "earnings") || strings.Contains(l, "q1") || strings.Contains(l, "q2") || strings.Contains(l, "q3") || strings.Contains(l, "q4"):
		return EventClassification{EventType: "EARNINGS", ImpactScore: 6, AffectedSymbols: []string{"NIFTY"}}
	case strings.Contains(l, "sebi") || strings.Contains(l, "tax") || strings.Contains(l, "regulation"):
		return EventClassification{EventType: "REGULATORY", ImpactScore: 7, AffectedSymbols: []string{"NIFTY"}}
	case strings.Contains(l, "fed") || strings.Contains(l, "crude") || strings.Contains(l, "global"):
		return EventClassification{EventType: "GLOBAL_MACRO", ImpactScore: 6, AffectedSymbols: []string{"NIFTY"}}
	default:
		return EventClassification{EventType: "SECTOR_NEWS", ImpactScore: 5, AffectedSymbols: []string{"NIFTY"}}
	}
}
