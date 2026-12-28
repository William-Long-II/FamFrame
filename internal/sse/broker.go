package sse

import (
	"fmt"
	"net/http"
	"sync"
	"time"
)

// Event represents a server-sent event broadcast to all clients in a household.
type Event struct {
	Type string
	Data string
}

// Broker manages live SSE connections grouped by household ID.
type Broker struct {
	mu      sync.RWMutex
	clients map[string]map[chan Event]struct{}
}

func NewBroker() *Broker {
	return &Broker{
		clients: make(map[string]map[chan Event]struct{}),
	}
}

func (b *Broker) Subscribe(householdID string) (chan Event, func()) {
	ch := make(chan Event, 16)
	b.mu.Lock()
	if b.clients[householdID] == nil {
		b.clients[householdID] = make(map[chan Event]struct{})
	}
	b.clients[householdID][ch] = struct{}{}
	b.mu.Unlock()

	cancel := func() {
		b.mu.Lock()
		if subs, ok := b.clients[householdID]; ok {
			delete(subs, ch)
			if len(subs) == 0 {
				delete(b.clients, householdID)
			}
		}
		b.mu.Unlock()
		close(ch)
	}
	return ch, cancel
}

// Publish broadcasts a non-blocking update to all connected clients for a household.
func (b *Broker) Publish(householdID, eventType, data string) {
	b.mu.RLock()
	subs := b.clients[householdID]
	for ch := range subs {
		select {
		case ch <- Event{Type: eventType, Data: data}:
		default:
			// Drop if client buffer is full
		}
	}
	b.mu.RUnlock()
}

// ServeHTTP streams SSE events to an authenticated client.
func (b *Broker) ServeHousehold(w http.ResponseWriter, r *http.Request, householdID string) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch, cancel := b.Subscribe(householdID)
	defer cancel()

	// Initial ping so client knows connection is live
	fmt.Fprintf(w, "event: connected\ndata: ok\n\n")
	flusher.Flush()

	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			fmt.Fprintf(w, ": heartbeat\n\n")
			flusher.Flush()
		case evt, ok := <-ch:
			if !ok {
				return
			}
			data := evt.Data
			if data == "" {
				data = "refresh"
			}
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", evt.Type, data)
			flusher.Flush()
		}
	}
}
