package modules

import (
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Event is a typed envelope exchanged across Core and Modules via the centralized EventBus.
type Event struct {
	EventID      string         `json:"event_id,omitempty"`
	Topic        string         `json:"topic"`
	SourceModule string         `json:"source_module"` // "core" or module_id
	ActorUserID  string         `json:"actor_user_id,omitempty"`
	ChannelID    string         `json:"channel_id,omitempty"`
	Audience     string         `json:"audience,omitempty"`
	Timestamp    int64          `json:"timestamp"`
	Payload      map[string]any `json:"payload,omitempty"`
}

// EventHandler processes a subscribed Event. Panics are caught so a single module never destabilizes Core.
type EventHandler func(Event)

type subscription struct {
	id       uint64
	moduleID string
	pattern  string
	handler  EventHandler
}

// EventBus coordinates decoupled Core->Module and Module<->Module event delivery.
type EventBus struct {
	mu      sync.RWMutex
	nextID  uint64
	subs    []subscription
	history []Event
	maxHist int
	log     *slog.Logger
}

func NewEventBus(log *slog.Logger) *EventBus {
	if log == nil {
		log = slog.Default()
	}
	return &EventBus{
		maxHist: 128,
		log:     log,
	}
}

func (b *EventBus) Subscribe(moduleID, pattern string, handler EventHandler) uint64 {
	if handler == nil || pattern == "" {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.nextID++
	id := b.nextID
	b.subs = append(b.subs, subscription{
		id:       id,
		moduleID: moduleID,
		pattern:  pattern,
		handler:  handler,
	})
	return id
}

func (b *EventBus) Unsubscribe(subID uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range b.subs {
		if b.subs[i].id == subID {
			b.subs = append(b.subs[:i], b.subs[i+1:]...)
			return
		}
	}
}

func (b *EventBus) UnsubscribeModule(moduleID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := b.subs[:0]
	for _, s := range b.subs {
		if s.moduleID != moduleID {
			out = append(out, s)
		}
	}
	b.subs = out
}

func (b *EventBus) Publish(ev Event) int {
	if ev.Topic == "" {
		return 0
	}
	if strings.TrimSpace(ev.EventID) == "" {
		ev.EventID = uuid.NewString()
	}
	if ev.Timestamp == 0 {
		ev.Timestamp = time.Now().Unix()
	}
	b.mu.Lock()
	b.history = append(b.history, ev)
	if len(b.history) > b.maxHist {
		b.history = b.history[len(b.history)-b.maxHist:]
	}
	matched := make([]subscription, 0, len(b.subs))
	for _, s := range b.subs {
		if matchTopic(s.pattern, ev.Topic) {
			matched = append(matched, s)
		}
	}
	b.mu.Unlock()

	delivered := 0
	for _, s := range matched {
		b.invokeSafe(s, ev)
		delivered++
	}
	return delivered
}

func (b *EventBus) Recent(limit int) []Event {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if limit <= 0 || limit > len(b.history) {
		limit = len(b.history)
	}
	out := make([]Event, limit)
	copy(out, b.history[len(b.history)-limit:])
	return out
}

func (b *EventBus) invokeSafe(s subscription, ev Event) {
	defer func() {
		if r := recover(); r != nil {
			b.log.Error("module event handler panicked", "module_id", s.moduleID, "topic", ev.Topic, "panic", r)
		}
	}()
	s.handler(ev)
}

func matchTopic(pattern, topic string) bool {
	if pattern == "*" || pattern == topic {
		return true
	}
	if strings.HasSuffix(pattern, ".*") {
		prefix := strings.TrimSuffix(pattern, "*")
		return strings.HasPrefix(topic, prefix)
	}
	return false
}
