// Package events holds the log ring (last 120 entries) and fans messages out to subscribers.
package events

import (
	"sync"
	"time"
)

const ringSize = 120

// Entry is one log line, in the JSON shape of the API.
type Entry struct {
	Timestamp  time.Time `json:"timestamp"`
	Level      string    `json:"level"` // info, warn, error, success
	Message    string    `json:"message"`
	InstanceID string    `json:"instance_id"`
}

// Msg is what a subscriber receives. Type "log" carries Entry; "stage" carries Stage, Message,
// Level; "state" only says "something changed, read the state again".
type Msg struct {
	Type    string
	Entry   Entry
	Stage   string
	Message string
	Level   string
}

// Hub keeps the log ring and fans messages out to subscribers.
type Hub struct {
	mu   sync.Mutex
	ring []Entry
	subs map[chan Msg]struct{}
}

func New() *Hub { return &Hub{subs: map[chan Msg]struct{}{}} }

// Log stores the entry (dropping the oldest past 120) and publishes it.
func (h *Hub) Log(e Entry) {
	h.mu.Lock()
	h.ring = append(h.ring, e)
	if len(h.ring) > ringSize {
		h.ring = h.ring[len(h.ring)-ringSize:]
	}
	h.mu.Unlock()
	h.publish(Msg{Type: "log", Entry: e})
}

func (h *Hub) Stage(stage, message, level string) {
	h.publish(Msg{Type: "stage", Stage: stage, Message: message, Level: level})
}

func (h *Hub) State() { h.publish(Msg{Type: "state"}) }

func (h *Hub) Entries() []Entry {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]Entry{}, h.ring...)
}

// Subscribe returns a channel and a cancel func that closes it.
func (h *Hub) Subscribe() (<-chan Msg, func()) {
	ch := make(chan Msg, 256)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if _, ok := h.subs[ch]; ok {
			delete(h.subs, ch)
			close(ch)
		}
	}
}

// publish never blocks. A subscriber whose buffer is full is removed and its channel closed
// rather than silently losing a stage or log message (a lost stage can leave the page's progress
// bar hanging). The WebSocket handler then exits; the page reconnects and gets a full state.
func (h *Hub) publish(m Msg) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		select {
		case ch <- m:
		default:
			delete(h.subs, ch) // deleting during range is safe in Go; cancel() sees it gone and skips close
			close(ch)
		}
	}
}
