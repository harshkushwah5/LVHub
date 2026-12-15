package monitoring

import (
	"bytes"

	"github.com/gofiber/fiber/v2"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/common/expfmt"
)

var (
	ResearchCyclesTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "research_cycles_total",
		Help: "Total research manager cycles executed.",
	})
	SignalsGeneratedTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "signals_generated_total",
		Help: "Total signals generated per agent and direction.",
	}, []string{"agent", "direction"})
	TradesSentTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "trades_sent_total",
		Help: "Total approved signals sent to LVTrade bridge.",
	})
	GateBlockedTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "gate_blocked_total",
		Help: "Total signals blocked by Release Gate.",
	}, []string{"reason"})

	ActiveSignals = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "active_signals",
		Help: "Currently active signal count.",
	})
	DailyPnL = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "daily_pnl",
		Help: "Current day realized PnL in INR.",
	})
	VixLevel = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "vix_level",
		Help: "Latest India VIX level.",
	})
	PCRValue = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "pcr_value",
		Help: "Latest OI Put-Call Ratio per symbol.",
	}, []string{"symbol"})

	AgentRunDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "agent_run_duration_seconds",
		Help:    "Agent execution latency in seconds.",
		Buckets: prometheus.DefBuckets,
	}, []string{"agent"})
	APIRequestDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "api_request_duration_seconds",
		Help:    "HTTP API request duration in seconds.",
		Buckets: prometheus.DefBuckets,
	}, []string{"endpoint"})
)

func init() {
	prometheus.MustRegister(
		ResearchCyclesTotal,
		SignalsGeneratedTotal,
		TradesSentTotal,
		GateBlockedTotal,
		ActiveSignals,
		DailyPnL,
		VixLevel,
		PCRValue,
		AgentRunDuration,
		APIRequestDuration,
	)
}

// GatherText renders registered Prometheus metrics in text exposition format.
func GatherText() (string, error) {
	mfs, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	enc := expfmt.NewEncoder(&buf, expfmt.NewFormat(expfmt.TypeTextPlain))
	for _, mf := range mfs {
		if err := enc.Encode(mf); err != nil {
			return "", err
		}
	}
	return buf.String(), nil
}

// FiberMetricsHandler serves Prometheus text metrics at GET /metrics.
func FiberMetricsHandler(c *fiber.Ctx) error {
	txt, err := GatherText()
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString(err.Error())
	}
	c.Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	return c.SendString(txt)
}
