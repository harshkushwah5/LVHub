package agents

import (
	"context"
	"time"
)

// Signal represents a directional trading signal produced by an agent.
type Signal struct {
	Type      string  `json:"type"`
	Symbol    string  `json:"symbol"`
	Direction string  `json:"direction"` // bullish, bearish, neutral
	Strength  float64 `json:"strength"`  // 0..1
}

// AgentReport is the standard output returned by every LVHub agent.
type AgentReport struct {
	Agent      string                 `json:"agent"`
	ReportType string                 `json:"report_type"`
	Symbol     string                 `json:"symbol"`
	Data       map[string]interface{} `json:"data"`
	Signals    []Signal               `json:"signals"`
	Confidence float64                `json:"confidence"`
	Timestamp  time.Time              `json:"timestamp"`
	// Reused is set when the manager reused this agent's last fresh report for consensus instead
	// of running it again (agent cadence); AgeSeconds is that report's age.
	Reused     bool    `json:"reused,omitempty"`
	AgeSeconds float64 `json:"age_seconds,omitempty"`
}

// Agent is implemented by all LVHub research agents.
type Agent interface {
	Name() string
	Run(ctx context.Context) (*AgentReport, error)
}
