package decisions

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/scorecard"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

func TestRunWithShadowAddsTwoShadowRowsWithoutChangingDecisionCount(t *testing.T) {
	s := &seeded{events: []storage.OpsEvent{recording}}
	var buf bytes.Buffer
	rows, err := RunWithShadow(context.Background(), s, "", &buf, false, time.Date(2026, 12, 27, 22, 0, 0, 0, ist))
	require.NoError(t, err)
	assert.Len(t, rows, 8)
	assert.Contains(t, buf.String(), scorecard.AgentVolatilityShadow)
	assert.Contains(t, buf.String(), "Scored sessions by day type")
	assert.Contains(t, buf.String(), "0 of 6 MET")
}
