// Package events provides a tiny in-process publish/subscribe broker. The
// application publishes control-plane events; SSE clients consume them through
// buffered channels. It is the producer/consumer seam of the control plane.
package events

import (
	"sync"

	"github.com/cosharelab/cosharelab/internal/domain"
)

// Broker fans out events to subscribers without blocking the producer.
type Broker struct {
	mu          sync.Mutex
	subscribers map[int]chan domain.Event
	nextID      int
	buffer      int
}

// New creates a broker. A non-positive buffer falls back to 64.
func New(buffer int) *Broker {
	if buffer <= 0 {
		buffer = 64
	}
	return &Broker{subscribers: make(map[int]chan domain.Event), buffer: buffer}
}

// Publish delivers an event to every subscriber. A slow consumer drops events
// rather than stalling scheduling or billing; the store remains the audit log.
func (b *Broker) Publish(event domain.Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, subscriber := range b.subscribers {
		select {
		case subscriber <- event:
		default:
			// Drop for this subscriber; reconnection replays from the store.
		}
	}
}

// Subscribe returns a channel and an idempotent cancel function.
func (b *Broker) Subscribe() (<-chan domain.Event, func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	id := b.nextID
	b.nextID++
	channel := make(chan domain.Event, b.buffer)
	b.subscribers[id] = channel
	once := sync.Once{}
	cancel := func() {
		once.Do(func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			if existing, ok := b.subscribers[id]; ok {
				delete(b.subscribers, id)
				close(existing)
			}
		})
	}
	return channel, cancel
}

// Subscribers reports the number of active consumers (for health/tests).
func (b *Broker) Subscribers() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.subscribers)
}
