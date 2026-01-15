// Package marketdata provides market data caching and service functionality.
package marketdata

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"trader/internal/exchange"
)

type ServiceConfig struct {
	Adapter      exchange.Adapter
	Symbols      []string
	PollInterval time.Duration
	Cache        *Cache
	Logger       *slog.Logger
}

type Service struct {
	adapter      exchange.Adapter
	symbols      []string
	pollInterval time.Duration
	cache        *Cache
	log          *slog.Logger

	onUpdate []func(BookTicker)

	mu sync.RWMutex
}

func NewService(cfg ServiceConfig) *Service {
	l := cfg.Logger
	if l == nil {
		l = slog.Default()
	}
	pi := cfg.PollInterval
	if pi <= 0 {
		pi = 500 * time.Millisecond
	}

	return &Service{
		adapter:      cfg.Adapter,
		symbols:      cfg.Symbols,
		pollInterval: pi,
		cache:        cfg.Cache,
		log:          l,
	}
}

func (s *Service) OnUpdate(fn func(BookTicker)) {
	if fn == nil {
		return
	}
	s.onUpdate = append(s.onUpdate, fn)
}

func (s *Service) UpdateSymbols(symbols []string) {
	s.mu.Lock()
	// копируем, чтобы внешний слайс не мутировал нас
	s.symbols = append([]string(nil), symbols...)
	s.mu.Unlock()
	s.log.Info("marketdata symbols updated", "symbols", len(symbols))
}

func (s *Service) Symbols() []string {
	s.mu.RLock()
	out := append([]string(nil), s.symbols...)
	s.mu.RUnlock()

	return out
}

func (s *Service) Run(ctx context.Context) {
	s.log.Info("marketdata started", "adapter", s.adapter.Name(), "symbols", len(s.symbols), "poll", s.pollInterval)

	// первый тик сразу
	s.pollOnce(ctx)

	t := time.NewTicker(s.pollInterval)
	defer t.Stop()

	for {
		select {
		case <-ctx.Done():
			s.log.Info("marketdata stopped")

			return
		case <-t.C:
			s.pollOnce(ctx)
		}
	}
}

func (s *Service) pollOnce(ctx context.Context) {
	s.mu.RLock()
	syms := append([]string(nil), s.symbols...)
	s.mu.RUnlock()

	tickers, err := s.adapter.GetBookTickers(ctx, syms)
	if err != nil {
		s.log.Warn("poll failed", "err", err)

		return
	}

	for _, bt := range tickers {
		if s.cache != nil {
			s.cache.Upsert(bt)
		}
		for _, cb := range s.onUpdate {
			cb(bt)
		}
	}
}
