package eventbus

import (
	"context"
	"sync"

	"github.com/rs/zerolog"
)

// EventBus fans out events to buffered Go channel subscribers without blocking publishers.
type EventBus struct {
	subscribers map[EventType][]chan Event
	mu          sync.RWMutex
	closed      bool
	log         zerolog.Logger
}

// New constructs an in-process EventBus.
func New(log zerolog.Logger) *EventBus {
	return &EventBus{
		subscribers: make(map[EventType][]chan Event),
		log:         log,
	}
}

// Subscribe creates a buffered channel receiving events of eventType.
func (b *EventBus) Subscribe(eventType EventType, bufferSize int) <-chan Event {
	if bufferSize <= 0 {
		bufferSize = 16
	}
	ch := make(chan Event, bufferSize)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		close(ch)
		return ch
	}
	b.subscribers[eventType] = append(b.subscribers[eventType], ch)
	return ch
}

// Publish sends event to all subscribers non-blockingly, dropping if a buffer is full.
func (b *EventBus) Publish(ctx context.Context, event Event) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.closed {
		return nil
	}
	for _, ch := range b.subscribers[event.Type] {
		select {
		case ch <- event:
		default:
			b.log.Warn().Str("event_type", string(event.Type)).Msg("eventbus subscriber buffer full; dropping event")
		}
	}
	return nil
}

// Unsubscribe removes ch from eventType and closes it.
func (b *EventBus) Unsubscribe(eventType EventType, ch <-chan Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	list := b.subscribers[eventType]
	for i, c := range list {
		if c == ch {
			b.subscribers[eventType] = append(list[:i], list[i+1:]...)
			close(c)
			return
		}
	}
}

// Close closes all subscriber channels.
func (b *EventBus) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	for k, list := range b.subscribers {
		for _, ch := range list {
			close(ch)
		}
		delete(b.subscribers, k)
	}
}
