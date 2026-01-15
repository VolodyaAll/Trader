// Package exchange defines interfaces and types for cryptocurrency exchange adapters.
package exchange

import (
	"context"
	"time"
)

// BookTicker — минимально достаточная модель для расчёта арбитража:
// лучший bid/ask и время снимка.
type BookTicker struct {
	Symbol    string
	BidPrice  float64
	BidQty    float64
	AskPrice  float64
	AskQty    float64
	Timestamp time.Time
}

type ExchangeInfo struct {
	// Raw оставляем на MVP как непрозрачное поле для отладки/будущего использования.
	Raw any
}

type Symbol struct {
	Symbol     string
	Base       string
	Quote      string
	MarketType string
}

// Adapter — базовый интерфейс биржи, чтобы потом добавить другие реализации.
type Adapter interface {
	Name() string

	// GetExchangeInfo — справочник символов/precision и т.п.
	GetExchangeInfo(ctx context.Context) (ExchangeInfo, error)

	// ListSymbols — нормализованный список торговых символов (base/quote + исходное имя).
	ListSymbols(ctx context.Context) ([]Symbol, error)

	// GetBookTickers — снимок top-of-book по символам (REST).
	GetBookTickers(ctx context.Context, symbols []string) ([]BookTicker, error)
}
