package api

import (
	"bufio"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/harshkushwah5/LVHub/internal/eventbus"
)

// SSEHandler streams live EventBus events to EventSource clients with optional ?filter=a,b and 30s heartbeats.
func (h *Handlers) SSEHandler(c *fiber.Ctx) error {
	c.Set("Content-Type", "text/event-stream")
	c.Set("Cache-Control", "no-cache")
	c.Set("Connection", "keep-alive")

	if h.bus == nil {
		return c.SendString(": no event bus configured\n\n")
	}

	filterRaw := strings.TrimSpace(c.Query("filter"))
	allowed := make(map[eventbus.EventType]bool)
	if filterRaw != "" {
		for _, f := range strings.Split(filterRaw, ",") {
			allowed[eventbus.EventType(strings.TrimSpace(f))] = true
		}
	} else {
		allowed[eventbus.EventPriceTick] = true
		allowed[eventbus.EventSignalFired] = true
		allowed[eventbus.EventRiskAlert] = true
		allowed[eventbus.EventOIChange] = true
		allowed[eventbus.EventKillSwitch] = true
	}

	merged := make(chan eventbus.Event, 64)
	done := make(chan struct{})

	var subs []struct {
		t  eventbus.EventType
		ch <-chan eventbus.Event
	}
	for et := range allowed {
		ch := h.bus.Subscribe(et, 32)
		subs = append(subs, struct {
			t  eventbus.EventType
			ch <-chan eventbus.Event
		}{t: et, ch: ch})
		go func(src <-chan eventbus.Event) {
			for {
				select {
				case <-done:
					return
				case ev, ok := <-src:
					if !ok {
						return
					}
					select {
					case merged <- ev:
					default:
					}
				}
			}
		}(ch)
	}

	c.Context().SetBodyStreamWriter(func(w *bufio.Writer) {
		defer close(done)
		defer func() {
			for _, s := range subs {
				h.bus.Unsubscribe(s.t, s.ch)
			}
		}()

		hb := time.NewTicker(30 * time.Second)
		defer hb.Stop()

		_, _ = fmt.Fprint(w, ": connected\n\n") // a failed write fails the Flush below, which ends the stream
		if err := w.Flush(); err != nil {
			return
		}

		for {
			select {
			case ev := <-merged:
				raw, _ := json.Marshal(ev)                                             // plain data: Marshal cannot fail
				_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, string(raw)) // a failed write fails the Flush below, which ends the stream
				if err := w.Flush(); err != nil {
					return
				}
			case <-hb.C:
				_, _ = fmt.Fprint(w, ": heartbeat\n\n") // a failed write fails the Flush below, which ends the stream
				if err := w.Flush(); err != nil {
					return
				}
			}
		}
	})
	return nil
}
