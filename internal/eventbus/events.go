package eventbus

import "time"

// EventType identifies a domain event on the in-process or PostgreSQL bus.
type EventType string

const (
	EventPriceTick   EventType = "price_tick"
	EventOIChange    EventType = "oi_change"
	EventSignalFired EventType = "signal_fired"
	EventTradeOpened EventType = "trade_opened"
	EventTradeClosed EventType = "trade_closed"
	EventRiskAlert   EventType = "risk_alert"
	EventKillSwitch  EventType = "kill_switch"
)

// Event is the standard envelope published on EventBus.
type Event struct {
	Type      EventType              `json:"type"`
	Payload   map[string]interface{} `json:"payload"`
	Timestamp time.Time              `json:"timestamp"`
}

// NewPriceTickEvent builds a price_tick event.
func NewPriceTickEvent(symbol string, ltp float64, volume int64) Event {
	return Event{
		Type:      EventPriceTick,
		Timestamp: time.Now().UTC(),
		Payload:   map[string]interface{}{"symbol": symbol, "ltp": ltp, "volume": volume},
	}
}

// NewOIChangeEvent builds an oi_change event.
func NewOIChangeEvent(symbol string, strike float64, optType string, changePct float64) Event {
	return Event{
		Type:      EventOIChange,
		Timestamp: time.Now().UTC(),
		Payload:   map[string]interface{}{"symbol": symbol, "strike": strike, "option_type": optType, "change_pct": changePct},
	}
}

// NewSignalFiredEvent builds a signal_fired event.
func NewSignalFiredEvent(symbol, direction string, strength float64) Event {
	return Event{
		Type:      EventSignalFired,
		Timestamp: time.Now().UTC(),
		Payload:   map[string]interface{}{"symbol": symbol, "direction": direction, "strength": strength},
	}
}

// NewTradeOpenedEvent builds a trade_opened event.
func NewTradeOpenedEvent(symbol, side string, qty int, price float64) Event {
	return Event{
		Type:      EventTradeOpened,
		Timestamp: time.Now().UTC(),
		Payload:   map[string]interface{}{"symbol": symbol, "side": side, "qty": qty, "price": price},
	}
}

// NewTradeClosedEvent builds a trade_closed event.
func NewTradeClosedEvent(symbol string, pnl float64) Event {
	return Event{
		Type:      EventTradeClosed,
		Timestamp: time.Now().UTC(),
		Payload:   map[string]interface{}{"symbol": symbol, "pnl": pnl},
	}
}

// NewRiskAlertEvent builds a risk_alert event.
func NewRiskAlertEvent(alert, severity string) Event {
	return Event{
		Type:      EventRiskAlert,
		Timestamp: time.Now().UTC(),
		Payload:   map[string]interface{}{"alert": alert, "severity": severity},
	}
}

// NewKillSwitchEvent builds a kill_switch event.
func NewKillSwitchEvent(reason string) Event {
	return Event{
		Type:      EventKillSwitch,
		Timestamp: time.Now().UTC(),
		Payload:   map[string]interface{}{"reason": reason},
	}
}
