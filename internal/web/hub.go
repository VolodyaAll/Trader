// Package web provides web server functionality for the application.
package web

import (
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"trader/internal/arb"
	"trader/internal/execution"
	"trader/internal/marketdata"
)

type event struct {
	Type string          `json:"type"`
	TS   time.Time       `json:"ts"`
	Data json.RawMessage `json:"data"`
}

type subscriber struct {
	ch chan event
}

type Hub struct {
	log *slog.Logger

	mu   sync.RWMutex
	subs map[*subscriber]struct{}

	latestTickers       []marketdata.BookTicker
	latestOpportunities []arb.Opportunity
	latestSimulations   []execution.Simulation
}

func NewHub(logger *slog.Logger) *Hub {
	l := logger
	if l == nil {
		l = slog.Default()
	}

	return &Hub{
		log:  l,
		subs: make(map[*subscriber]struct{}),
	}
}

func (h *Hub) Subscribe(buffer int) (ch <-chan event, unsubscribe func()) {
	if buffer <= 0 {
		buffer = 128
	}
	s := &subscriber{ch: make(chan event, buffer)}
	h.mu.Lock()
	h.subs[s] = struct{}{}
	h.mu.Unlock()

	return s.ch, func() {
		h.mu.Lock()
		delete(h.subs, s)
		close(s.ch)
		h.mu.Unlock()
	}
}

func (h *Hub) PublishTicker(t marketdata.BookTicker) {
	h.mu.Lock()
	// keep last 200
	h.latestTickers = append([]marketdata.BookTicker{t}, h.latestTickers...)
	if len(h.latestTickers) > 200 {
		h.latestTickers = h.latestTickers[:200]
	}
	h.mu.Unlock()

	h.broadcast("ticker", t)
}

//nolint:gocritic
func (h *Hub) PublishOpportunity(op arb.Opportunity) {
	h.mu.Lock()
	h.latestOpportunities = append([]arb.Opportunity{op}, h.latestOpportunities...)
	if len(h.latestOpportunities) > 100 {
		h.latestOpportunities = h.latestOpportunities[:100]
	}
	h.mu.Unlock()

	h.broadcast("opportunity", op)
}

//nolint:gocritic
func (h *Hub) PublishSimulation(sim execution.Simulation) {
	h.mu.Lock()
	h.latestSimulations = append([]execution.Simulation{sim}, h.latestSimulations...)
	if len(h.latestSimulations) > 100 {
		h.latestSimulations = h.latestSimulations[:100]
	}
	h.mu.Unlock()

	h.broadcast("simulation", sim)
}

func (h *Hub) Snapshot() (tickers []marketdata.BookTicker, opps []arb.Opportunity, sims []execution.Simulation) {
	h.mu.RLock()
	tickers = append([]marketdata.BookTicker(nil), h.latestTickers...)
	opps = append([]arb.Opportunity(nil), h.latestOpportunities...)
	sims = append([]execution.Simulation(nil), h.latestSimulations...)
	h.mu.RUnlock()

	return
}

func (h *Hub) broadcast(typ string, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	ev := event{
		Type: typ,
		TS:   time.Now(),
		Data: b,
	}

	h.mu.RLock()
	for s := range h.subs {
		select {
		case s.ch <- ev:
		default:
			// drop under backpressure
		}
	}
	h.mu.RUnlock()
}
