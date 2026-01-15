// Package arb provides arbitrage engine and triangle calculation logic.
package arb

import (
	"context"
	"log/slog"
	"math"
	"sync"
	"time"

	"trader/internal/marketdata"
)

type EngineConfig struct {
	MinProfitBps int
	SlippageBps  int
	TakerFeeBps  int
	StartAmount  float64
	Triangles    []Triangle
	Logger       *slog.Logger
}

type Engine struct {
	cache *marketdata.Cache
	cfg   EngineConfig
	log   *slog.Logger

	onOpp []func(Opportunity)

	lastEmit map[Triangle]time.Time

	mu sync.RWMutex
}

type pair struct{ base, quote string }

func NewEngine(cache *marketdata.Cache, cfg EngineConfig) *Engine {
	l := cfg.Logger
	if l == nil {
		l = slog.Default()
	}
	if cfg.StartAmount <= 0 {
		cfg.StartAmount = 100
	}

	return &Engine{
		cache:    cache,
		cfg:      cfg,
		log:      l,
		lastEmit: make(map[Triangle]time.Time),
	}
}

func (e *Engine) OnOpportunity(fn func(Opportunity)) {
	if fn == nil {
		return
	}
	e.onOpp = append(e.onOpp, fn)
}

func (e *Engine) UpdateConfig(cfg EngineConfig) {
	e.mu.Lock()
	// сохраняем только изменяемые поля (кеш/логика остаётся в Engine)
	e.cfg.MinProfitBps = cfg.MinProfitBps
	e.cfg.SlippageBps = cfg.SlippageBps
	e.cfg.TakerFeeBps = cfg.TakerFeeBps
	if cfg.StartAmount > 0 {
		e.cfg.StartAmount = cfg.StartAmount
	}
	if cfg.Triangles != nil {
		e.cfg.Triangles = cfg.Triangles
	}
	e.mu.Unlock()
	e.log.Info("arb config updated", "triangles", len(cfg.Triangles), "minProfitBps", cfg.MinProfitBps)
}

func (e *Engine) ConfigSnapshot() EngineConfig {
	e.mu.RLock()
	out := e.cfg
	// copy slice
	out.Triangles = append([]Triangle(nil), e.cfg.Triangles...)
	e.mu.RUnlock()

	return out
}

func (e *Engine) Run(ctx context.Context) {
	e.mu.RLock()
	tris := len(e.cfg.Triangles)
	e.mu.RUnlock()
	e.log.Info("arb engine started", "triangles", tris)

	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()

	for {
		select {
		case <-ctx.Done():
			e.log.Info("arb engine stopped")

			return
		case <-t.C:
			e.tick()
		}
	}
}

func (e *Engine) tick() {
	if e.cache == nil {
		return
	}
	snap := e.cache.Snapshot()
	if len(snap) == 0 {
		return
	}

	e.mu.RLock()
	cfg := e.cfg
	// copy slice to avoid races if обновят triangles
	cfg.Triangles = append([]Triangle(nil), e.cfg.Triangles...)
	e.mu.RUnlock()

	// индексируем символы по base/quote, чтобы быстро находить пары
	idx := make(map[pair]string, len(snap))
	for sym := range snap {
		b, q, ok := parseSymbol(sym)
		if !ok {
			continue
		}
		idx[pair{base: b, quote: q}] = sym
	}

	now := time.Now()

	for _, tri := range cfg.Triangles {
		legs, ok := buildLegs(tri, idx)
		if !ok {
			continue
		}
		op, ok := e.evalTriangle(tri, legs, snap, now)
		if !ok {
			continue
		}
		if int(math.Floor(op.ProfitBps)) < cfg.MinProfitBps {
			continue
		}

		// throttle эмит по одному треугольнику
		if last, ok := e.lastEmit[tri]; ok {
			if now.Sub(last) < 500*time.Millisecond {
				continue
			}
		}
		e.lastEmit[tri] = now

		for _, cb := range e.onOpp {
			cb(op)
		}
	}
}

func buildLegs(tri Triangle, idx map[pair]string) ([3]Leg, bool) {
	var legs [3]Leg

	l1, ok := findLeg(tri.A, tri.B, idx)
	if !ok {
		return legs, false
	}
	l2, ok := findLeg(tri.B, tri.C, idx)
	if !ok {
		return legs, false
	}
	l3, ok := findLeg(tri.C, tri.A, idx)
	if !ok {
		return legs, false
	}

	legs[0] = l1
	legs[1] = l2
	legs[2] = l3

	return legs, true
}

func findLeg(from, to string, idx map[pair]string) (Leg, bool) {
	// 1) если есть from/to — можно SELL base=from за quote=to
	if sym, ok := idx[pair{base: from, quote: to}]; ok {
		return Leg{Symbol: sym, Side: SideSell, From: from, To: to}, true
	}
	// 2) если есть to/from — можно BUY base=to за quote=from
	if sym, ok := idx[pair{base: to, quote: from}]; ok {
		return Leg{Symbol: sym, Side: SideBuy, From: from, To: to}, true
	}

	return Leg{}, false
}

//nolint:gocritic
func (e *Engine) evalTriangle(
	tri Triangle, legs [3]Leg, snap map[string]marketdata.BookTicker, now time.Time,
) (Opportunity, bool) {
	e.mu.RLock()
	fee := e.cfg.TakerFeeBps
	slip := e.cfg.SlippageBps
	startAmount := e.cfg.StartAmount
	e.mu.RUnlock()

	amt := startAmount
	start := amt

	per := make([]LegResult, 0, 3)

	for _, leg := range legs {
		bt, ok := snap[leg.Symbol]
		if !ok {
			return Opportunity{}, false
		}

		lr := LegResult{Leg: leg, InAmount: amt, FeeBps: fee, SlippageBps: slip}

		switch leg.Side {
		case SideSell:
			// from == base, to == quote: amountOut = amountIn * bid
			if bt.BidPrice <= 0 {
				return Opportunity{}, false
			}
			if bt.BidQty > 0 && amt > bt.BidQty {
				lr.LiquidityOK = false
				lr.LiquidityMsg = "start amount > bidQty"

				return Opportunity{}, false
			}
			lr.LiquidityOK = true

			price := bt.BidPrice * (1.0 - float64(slip)/10000.0)
			out := amt * price
			out *= (1.0 - float64(fee)/10000.0)

			lr.PriceUsed = price
			lr.OutAmount = out
			amt = out

		case SideBuy:
			// from == quote, to == base: amountOut = amountIn / ask
			if bt.AskPrice <= 0 {
				return Opportunity{}, false
			}
			// максимальный quote, который можно потратить по лучшему ask: askPrice * askQty
			if bt.AskQty > 0 && amt > bt.AskPrice*bt.AskQty {
				lr.LiquidityOK = false
				lr.LiquidityMsg = "quote amount > askPrice*askQty"

				return Opportunity{}, false
			}
			lr.LiquidityOK = true

			price := bt.AskPrice * (1.0 + float64(slip)/10000.0)
			out := amt / price
			out *= (1.0 - float64(fee)/10000.0)

			lr.PriceUsed = price
			lr.OutAmount = out
			amt = out
		default:
			return Opportunity{}, false
		}

		per = append(per, lr)
	}

	if start <= 0 {
		return Opportunity{}, false
	}
	profitBps := (amt - start) / start * 10000.0

	return Opportunity{
		Triangle:   tri,
		Legs:       legs,
		StartAsset: tri.A,
		StartAmt:   start,
		EndAmt:     amt,
		ProfitBps:  profitBps,
		Timestamp:  now,
		PerLeg:     per,
	}, true
}
