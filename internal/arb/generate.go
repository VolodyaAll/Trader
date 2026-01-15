// Package arb provides arbitrage engine and triangle calculation logic.
package arb

import (
	"sort"

	"trader/internal/exchange"
)

// BuildUniverse строит:
// - набор символов для marketdata polling (по одному на каждую пару активов)
// - все циклы треугольного арбитража (3 старта * 2 направления) для каждой тройки активов
//
//nolint:gocyclo
func BuildUniverse(symbols []exchange.Symbol) (marketSymbols []string, triangles []Triangle) {
	// key unordered pair => chosen symbol
	type edgeKey struct{ a, b string }

	edges := make(map[edgeKey]string)
	assetsSet := make(map[string]struct{})

	for _, s := range symbols {
		if s.Symbol == "" || s.Base == "" || s.Quote == "" {
			continue
		}
		a, b := s.Base, s.Quote
		if a > b {
			a, b = b, a
		}
		k := edgeKey{a: a, b: b}
		if _, exists := edges[k]; !exists {
			edges[k] = s.Symbol
		}
		assetsSet[s.Base] = struct{}{}
		assetsSet[s.Quote] = struct{}{}
	}

	assets := make([]string, 0, len(assetsSet))
	for a := range assetsSet {
		assets = append(assets, a)
	}
	sort.Strings(assets)

	// market symbols
	marketSymbols = make([]string, 0, len(edges))
	for _, sym := range edges {
		marketSymbols = append(marketSymbols, sym)
	}
	sort.Strings(marketSymbols)

	hasEdge := func(x, y string) bool {
		a, b := x, y
		if a > b {
			a, b = b, a
		}
		_, ok := edges[edgeKey{a: a, b: b}]

		return ok
	}

	// triangles: unordered triples -> 6 cycles
	triangles = make([]Triangle, 0)
	for i := 0; i < len(assets); i++ {
		for j := i + 1; j < len(assets); j++ {
			for k := j + 1; k < len(assets); k++ {
				a, b, c := assets[i], assets[j], assets[k]
				if !hasEdge(a, b) || !hasEdge(b, c) || !hasEdge(a, c) {
					continue
				}
				// 2 направления * 3 старта
				triangles = append(triangles,
					Triangle{A: a, B: b, C: c},
					Triangle{A: a, B: c, C: b},
					Triangle{A: b, B: a, C: c},
					Triangle{A: b, B: c, C: a},
					Triangle{A: c, B: a, C: b},
					Triangle{A: c, B: b, C: a},
				)
			}
		}
	}

	return marketSymbols, triangles
}
