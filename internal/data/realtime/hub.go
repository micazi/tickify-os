package realtime

import (
	"strings"
	"sync"

	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/ports"
)

// Event represents a live feed update or overflow refresh signal.
type Event struct {
	Tick            entities.Tick
	Refresh         bool
	HistoryRevision int64
}

// Hub fans out committed Tick events and Decision resolution wakeups.
type Hub struct {
	mu          sync.Mutex
	closed      bool
	done        chan struct{}
	subscribers map[chan Event]map[string]bool
	waiters     map[string]map[chan struct{}]struct{}
}

// NewHub constructs an empty realtime Hub.
func NewHub() *Hub {
	return &Hub{
		done:        make(chan struct{}),
		subscribers: make(map[chan Event]map[string]bool),
		waiters:     make(map[string]map[chan struct{}]struct{}),
	}
}

// Subscribe registers an unfiltered live SSE event channel and returns an unsubscribe func.
func (h *Hub) Subscribe() (<-chan Event, func()) {
	return h.SubscribeFiltered(nil)
}

// SubscribeFiltered registers a live SSE event channel filtered case-insensitively by topics.
// Passing nil or an empty slice subscribes to all Ticks.
func (h *Hub) SubscribeFiltered(topics []string) (<-chan Event, func()) {
	var filter map[string]bool
	if len(topics) > 0 {
		filter = make(map[string]bool, len(topics))
		for _, topic := range topics {
			lower := strings.ToLower(strings.TrimSpace(topic))
			if lower != "" {
				filter[lower] = true
			}
		}
		if len(filter) == 0 {
			filter = nil
		}
	}
	ch := make(chan Event, 16)
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		close(ch)
		return ch, func() {}
	}
	h.subscribers[ch] = filter
	h.mu.Unlock()

	var once sync.Once
	return ch, func() {
		once.Do(func() {
			h.mu.Lock()
			if _, ok := h.subscribers[ch]; ok {
				delete(h.subscribers, ch)
				close(ch)
			}
			h.mu.Unlock()
		})
	}
}

func matchesTopicFilter(filter map[string]bool, tickTopics []string) bool {
	if len(filter) == 0 {
		return true
	}
	for _, topic := range tickTopics {
		if filter[strings.ToLower(topic)] {
			return true
		}
	}
	return false
}

// Publish delivers a committed Tick snapshot to all matching active subscribers.
// Slow subscribers have their queue drained and receive a Refresh signal.
func (h *Hub) Publish(tick entities.Tick) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	for ch, filter := range h.subscribers {
		if !matchesTopicFilter(filter, tick.Topics) {
			continue
		}
		enqueue(ch, Event{Tick: tick}, Event{Refresh: true})
	}
}

// PublishHistoryRevision broadcasts a committed visibility change to all filters.
func (h *Hub) PublishHistoryRevision(revision int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	event := Event{Refresh: true, HistoryRevision: revision}
	for ch := range h.subscribers {
		// If we drop queued events, reconcile after the signal even when a
		// more recent History revision has already arrived via another path.
		enqueue(ch, event, Event{Refresh: true})
	}
}

func enqueue(ch chan Event, update, overflow Event) {
	select {
	case ch <- update:
		return
	default:
	}
	for {
		select {
		case <-ch:
		default:
			ch <- overflow
			return
		}
	}
}

// SubscriberCount returns the number of active SSE subscribers.
func (h *Hub) SubscriberCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subscribers)
}

// SubscribeDecision registers a one-shot wakeup channel for decisionID.
func (h *Hub) SubscribeDecision(decisionID string) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return ch, func() {}
	}
	set := h.waiters[decisionID]
	if set == nil {
		set = make(map[chan struct{}]struct{})
		h.waiters[decisionID] = set
	}
	set[ch] = struct{}{}
	h.mu.Unlock()

	var once sync.Once
	return ch, func() {
		once.Do(func() {
			h.mu.Lock()
			if set := h.waiters[decisionID]; set != nil {
				delete(set, ch)
				if len(set) == 0 {
					delete(h.waiters, decisionID)
				}
			}
			h.mu.Unlock()
		})
	}
}

// NotifyDecision wakes all goroutines awaiting decisionID.
func (h *Hub) NotifyDecision(decisionID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.waiters[decisionID] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// DecisionWaiter returns a ports.DecisionWaiter backed by this Hub.
func (h *Hub) DecisionWaiter() ports.DecisionWaiter {
	return decisionWaiter{hub: h}
}

type decisionWaiter struct {
	hub *Hub
}

func (w decisionWaiter) Subscribe(decisionID string) (<-chan struct{}, func()) {
	if w.hub == nil {
		return nil, func() {}
	}
	return w.hub.SubscribeDecision(decisionID)
}

func (w decisionWaiter) Notify(decisionID string) {
	if w.hub != nil {
		w.hub.NotifyDecision(decisionID)
	}
}

// Done returns a channel closed when Close is called.
func (h *Hub) Done() <-chan struct{} {
	return h.done
}

// Close closes all active subscriber channels, signals Done, and prevents future subscriptions.
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.closed = true
	close(h.done)
	for ch := range h.subscribers {
		close(ch)
		delete(h.subscribers, ch)
	}
}
