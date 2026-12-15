package correlation

import (
	"context"
	"fmt"
	"math"
	"sync"

	"github.com/harshkushwah5/LVHub/internal/eventbus"
)

// VIXAnalyzer tracks VIX regime (calm/normal/elevated/panic) and 1-day velocity.
type VIXAnalyzer struct {
	mu       sync.RWMutex
	regime   string
	velocity float64
	current  float64
	bus      *eventbus.EventBus
}

// NewVIXAnalyzer constructs a VIXAnalyzer.
func NewVIXAnalyzer(bus *eventbus.EventBus) *VIXAnalyzer {
	return &VIXAnalyzer{regime: "normal", bus: bus}
}

// Update computes VIX regime and velocity (%) and publishes high-severity EventRiskAlert if spike > 15%.
func (v *VIXAnalyzer) Update(ctx context.Context, prevVIX, currVIX float64) (string, float64) {
	regime := "normal"
	switch {
	case currVIX < 13.0:
		regime = "calm"
	case currVIX <= 18.0:
		regime = "normal"
	case currVIX <= 25.0:
		regime = "elevated"
	default:
		regime = "panic"
	}

	vel := 0.0
	if prevVIX > 0 {
		vel = math.Round(((currVIX-prevVIX)/prevVIX)*10000) / 100
	}

	v.mu.Lock()
	v.regime = regime
	v.velocity = vel
	v.current = currVIX
	v.mu.Unlock()

	if vel > 15.0 && v.bus != nil {
		_ = v.bus.Publish(ctx, eventbus.NewRiskAlertEvent(fmt.Sprintf("VIX spiked %.1f%% (now %.2f, regime=%s)", vel, currVIX, regime), "high"))
	}
	return regime, vel
}

// GetRegime returns the latest classified VIX regime.
func (v *VIXAnalyzer) GetRegime() string {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.regime
}

// GetVelocity returns the latest 1-day VIX change percentage.
func (v *VIXAnalyzer) GetVelocity() float64 {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.velocity
}
