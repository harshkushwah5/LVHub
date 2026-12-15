package correlation

import (
	"context"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"

	"github.com/harshkushwah5/LVHub/internal/eventbus"
)

func TestPearsonCorrelationAndVIXSpikeAlert(t *testing.T) {
	bus := eventbus.New(zerolog.Nop())
	defer bus.Close()
	alertCh := bus.Subscribe(eventbus.EventRiskAlert, 4)

	assert.InDelta(t, 1.0, Pearson([]float64{1, 2, 3, 4}, []float64{2, 4, 6, 8}), 0.001)
	assert.InDelta(t, -1.0, Pearson([]float64{1, 2, 3, 4}, []float64{8, 6, 4, 2}), 0.001)

	ce := NewCorrelationEngine(nil, nil, bus, zerolog.Nop())
	res := ce.ComputeAndStore(context.Background(),
		map[string][]float64{
			"NIFTY":     {100, 102, 104, 106},
			"BANKNIFTY": {200, 204, 208, 212},
		},
		map[string]float64{"NIFTY-BANKNIFTY": 0.2},
	)
	assert.InDelta(t, 1.0, res["NIFTY-BANKNIFTY"], 0.001)
	ev := <-alertCh
	assert.Equal(t, "medium", ev.Payload["severity"])

	vix := NewVIXAnalyzer(bus)
	reg, vel := vix.Update(context.Background(), 14.0, 19.0) // +35.7% spike
	assert.Equal(t, "elevated", reg)
	assert.Greater(t, vel, 15.0)
	ev2 := <-alertCh
	assert.Equal(t, "high", ev2.Payload["severity"])
}
