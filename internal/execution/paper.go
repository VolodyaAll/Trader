// Package execution provides paper trading simulation functionality.
package execution

import (
	"log/slog"
	"time"

	"trader/internal/arb"
)

type PaperConfig struct {
	SlippageBps int
	TakerFeeBps int

	// FillRatio — упрощённая модель частичного исполнения (0..1).
	// В MVP по умолчанию 1.0.
	FillRatio float64

	Logger *slog.Logger
}

type Paper struct {
	cfg PaperConfig
	log *slog.Logger
}

func NewPaper(cfg PaperConfig) *Paper {
	l := cfg.Logger
	if l == nil {
		l = slog.Default()
	}
	if cfg.FillRatio <= 0 || cfg.FillRatio > 1 {
		cfg.FillRatio = 1
	}

	return &Paper{cfg: cfg, log: l}
}

type Simulation struct {
	Triangle   arb.Triangle
	StartAsset string
	StartAmt   float64
	EndAmt     float64
	ProfitBps  float64
	Timestamp  time.Time

	FillRatio float64

	SourceOpportunity arb.Opportunity
}

//nolint:gocritic
func (p *Paper) Simulate(op arb.Opportunity) (Simulation, bool) {
	if op.StartAmt <= 0 {
		return Simulation{}, false
	}
	end := op.EndAmt * p.cfg.FillRatio
	profitBps := (end - op.StartAmt) / op.StartAmt * 10000.0

	return Simulation{
		Triangle:          op.Triangle,
		StartAsset:        op.StartAsset,
		StartAmt:          op.StartAmt,
		EndAmt:            end,
		ProfitBps:         profitBps,
		Timestamp:         time.Now(),
		FillRatio:         p.cfg.FillRatio,
		SourceOpportunity: op,
	}, true
}
