package news

import "strings"

// DefaultSourceWeights maps news domains to credibility weights.
var DefaultSourceWeights = map[string]float64{
	"reuters.com":       1.0,
	"bloomberg.com":     1.0,
	"economictimes.com": 0.8,
	"moneycontrol.com":  0.7,
	"livemint.com":      0.7,
	"ndtv.com/business": 0.6,
	"twitter.com":       0.3,
	"reddit.com":        0.3,
}

// ScoredArticle pairs an article sentiment score with its source URL or name.
type ScoredArticle struct {
	Source    string
	Sentiment float64
}

// GetWeight matches domain in source and returns its credibility weight (default 0.5).
func GetWeight(source string) float64 {
	s := strings.ToLower(strings.TrimSpace(source))
	for domain, w := range DefaultSourceWeights {
		if strings.Contains(s, domain) {
			return w
		}
	}
	return 0.5
}

// WeightedSentiment computes sum(sentiment * weight) / sum(weight).
func WeightedSentiment(articles []ScoredArticle) float64 {
	var num, den float64
	for _, a := range articles {
		w := GetWeight(a.Source)
		num += a.Sentiment * w
		den += w
	}
	if den == 0 {
		return 0
	}
	return num / den
}
