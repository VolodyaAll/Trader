// Package arb provides arbitrage engine and triangle calculation logic.
package arb

import (
	"strings"
)

// - BTCUSDT (fallback, если без '/').
func parseSymbol(sym string) (base, quote string, ok bool) {
	s := strings.TrimSpace(sym)
	if s == "" {
		return "", "", false
	}
	// Dzengi пример в доке: BTC/USD_LEVERAGE
	// Сначала отрежем суффикс после первого '_' (часто это режим).
	if i := strings.IndexByte(s, '_'); i > 0 {
		s = s[:i]
	}

	if strings.Contains(s, "/") {
		parts := strings.Split(s, "/")
		if len(parts) != 2 {
			return "", "", false
		}
		b := strings.TrimSpace(parts[0])
		q := strings.TrimSpace(parts[1])
		if b == "" || q == "" {
			return "", "", false
		}

		return b, q, true
	}

	// fallback: неизвестно как делить, оставим как есть
	return "", "", false
}
