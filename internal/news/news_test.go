package news

import (
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEventDetectorAndSourceWeighting(t *testing.T) {
	ed := NewEventDetector(nil, nil, zerolog.Nop())
	cls, err := ed.Classify(context.Background(), "RBI holds repo rate steady in MPC meeting", "Liquidity positive", "economictimes.com", time.Now())
	require.NoError(t, err)
	assert.Equal(t, "RBI_POLICY", cls.EventType)

	assert.Equal(t, 1.0, GetWeight("https://www.reuters.com/markets"))
	assert.Equal(t, 0.3, GetWeight("https://reddit.com/r/india"))

	ws := WeightedSentiment([]ScoredArticle{
		{Source: "reuters.com", Sentiment: 0.8},
		{Source: "reddit.com", Sentiment: -0.4},
	})
	assert.Greater(t, ws, 0.4)
}
