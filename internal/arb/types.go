package arb

import (
	"time"
)

type Side string

const (
	SideBuy  Side = "BUY"
	SideSell Side = "SELL"
)

type Triangle struct {
	A string
	B string
	C string
}

type Leg struct {
	Symbol string
	Side   Side
	From   string
	To     string
}

type Opportunity struct {
	Triangle   Triangle
	Legs       [3]Leg
	StartAsset string
	StartAmt   float64
	EndAmt     float64
	ProfitBps  float64
	Timestamp  time.Time

	// Debug
	PerLeg []LegResult
}

type LegResult struct {
	Leg          Leg
	InAmount     float64
	OutAmount    float64
	PriceUsed    float64
	FeeBps       int
	SlippageBps  int
	LiquidityOK  bool
	LiquidityMsg string
}

func FromConfig(in []struct {
	A string `yaml:"a"`
	B string `yaml:"b"`
	C string `yaml:"c"`
}) []Triangle {
	out := make([]Triangle, 0, len(in))
	for _, t := range in {
		if t.A == "" || t.B == "" || t.C == "" {
			continue
		}
		out = append(out, Triangle{A: t.A, B: t.B, C: t.C})
	}

	return out
}
