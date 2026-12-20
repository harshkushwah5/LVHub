package correlation

import (
	"sync"

	"github.com/harshkushwah5/LVHub/internal/eventbus"
)

// VIXAnalyzer tracks VIX regime (calm/normal/elevated/panic) and 1-day velocity.
type VIXAnalyzer struct {
	mu       sync.RWMutex
	regime   string
	velocity float64
	bus      *eventbus.EventBus
}

// NewVIXAnalyzer constructs a VIXAnalyzer.
func NewVIXAnalyzer(bus *eventbus.EventBus) *VIXAnalyzer {
	return &VIXAnalyzer{regime: "normal", bus: bus}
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
