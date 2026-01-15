// Package dzengi provides the Dzengi exchange adapter implementation.
package dzengi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"trader/internal/exchange"
)

// Документация по общим принципам REST API (base URLs, подпись, timestamp):
// https://dzengi.com/ru/general-rest-api-information
// Swagger:
// https://apitradedoc.dzengi.com/swagger-ui.html#/

type Config struct {
	RestBaseURL  string
	APIKey       string
	APISecret    string
	RecvWindowMS int
	Logger       *slog.Logger
	HTTPClient   *http.Client
}

type Client struct {
	restBaseURL string
	apiKey      string
	apiSecret   string
	recvWindow  int
	log         *slog.Logger
	http        *http.Client

	bookTickerPath string
	depthPath      string
}

func New(cfg Config) *Client {
	l := cfg.Logger
	if l == nil {
		l = slog.Default()
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	recv := cfg.RecvWindowMS
	if recv <= 0 {
		recv = 60000
	}

	return &Client{
		restBaseURL:    strings.TrimRight(cfg.RestBaseURL, "/"),
		apiKey:         cfg.APIKey,
		apiSecret:      cfg.APISecret,
		recvWindow:     recv,
		log:            l,
		http:           hc,
		bookTickerPath: "/api/v1/ticker/bookTicker",
		depthPath:      "/api/v1/depth",
	}
}

func (c *Client) Name() string { return "dzengi" }

func (c *Client) GetExchangeInfo(ctx context.Context) (exchange.ExchangeInfo, error) {
	// В Dzengi Swagger есть exchangeInfo, аналогично binance-стилю: GET /api/v1/exchangeInfo
	u := c.restBaseURL + "/api/v1/exchangeInfo"

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, http.NoBody)
	if err != nil {
		return exchange.ExchangeInfo{}, err
	}

	var raw any
	if err := c.doJSON(req, &raw); err != nil {
		return exchange.ExchangeInfo{}, err
	}

	return exchange.ExchangeInfo{Raw: raw}, nil
}

func (c *Client) ListSymbols(ctx context.Context) ([]exchange.Symbol, error) {
	info, err := c.GetExchangeInfo(ctx)
	if err != nil {
		return nil, err
	}

	return extractSymbols(info.Raw)
}

//nolint:gocyclo
func (c *Client) GetBookTickers(ctx context.Context, symbols []string) ([]exchange.BookTicker, error) {
	// Обычно endpoint: GET /api/v1/ticker/bookTicker (binance-like)
	// В MVP делаем 2 стратегии:
	// - если сервер поддерживает "all": без параметров, фильтруем локально
	// - если нет: пробуем по одному symbol (fallback)

	all, err := c.getAllBookTickers(ctx)
	if err == nil {
		if len(symbols) == 0 {
			return all, nil
		}
		need := make(map[string]struct{}, len(symbols))
		for _, s := range symbols {
			need[s] = struct{}{}
		}
		out := make([]exchange.BookTicker, 0, len(symbols))
		for _, t := range all {
			if _, ok := need[t.Symbol]; ok {
				out = append(out, t)
			}
		}
		if len(out) > 0 {
			return out, nil
		}
	}

	// fallback: по одному symbol
	out := make([]exchange.BookTicker, 0, len(symbols))
	var firstErr error
	failed := 0
	for _, s := range symbols {
		// 1) bookTicker by symbol
		bt, err := c.getBookTickerBySymbol(ctx, s)
		if err == nil {
			out = append(out, bt)

			continue
		}

		// 2) depth fallback (лучший bid/ask из стакана)
		bt2, err2 := c.getTopFromDepth(ctx, s)
		if err2 == nil {
			out = append(out, bt2)

			continue
		}

		// 3) depth fallback со «срезанным» суффиксом (на всякий случай для некоторых рынков)
		s2 := normalizeMarketSymbol(s)
		if s2 != s {
			if bt3, err3 := c.getTopFromDepth(ctx, s2); err3 == nil {
				// сохраняем исходный символ в ответе, чтобы совпадало с universe
				bt3.Symbol = s
				out = append(out, bt3)

				continue
			}
		}

		failed++
		if firstErr == nil {
			firstErr = fmt.Errorf("symbol %q: bookTicker failed (%w); depth failed (%w)", s, err, err2)
		}
	}
	if len(out) == 0 {
		if firstErr != nil {
			return nil, firstErr
		}

		return nil, errors.New("no tickers fetched")
	}
	if failed > 0 {
		c.log.Warn("some symbols failed to fetch", "failed", failed, "total", len(symbols))
	}

	return out, nil
}

func extractSymbols(raw any) ([]exchange.Symbol, error) {
	// ожидаем binance-like:
	// { "symbols": [ { "symbol":"BTC/USD", "baseAsset":"BTC", "quoteAsset":"USD" }, ... ] }
	// но делаем максимально гибко.

	m, ok := raw.(map[string]any)
	if !ok {
		return nil, errors.New("exchangeInfo: unexpected shape")
	}
	v, ok := m["symbols"]
	if !ok {
		// иногда может быть data.symbols
		if data, ok2 := m["data"].(map[string]any); ok2 {
			v = data["symbols"]
		}
	}
	arr, ok := v.([]any)
	if !ok || len(arr) == 0 {
		return nil, errors.New("exchangeInfo: symbols empty")
	}

	out := make([]exchange.Symbol, 0, len(arr))
	for _, it := range arr {
		switch x := it.(type) {
		case string:
			b, q, ok := parseSymbolLocal(x)
			if !ok {
				continue
			}
			out = append(out, exchange.Symbol{Symbol: x, Base: b, Quote: q})
		case map[string]any:
			sym, _ := x["symbol"].(string)
			if sym == "" {
				continue
			}
			base := firstString(x, "baseAsset", "base", "base_asset")
			quote := firstString(x, "quoteAsset", "quote", "quote_asset")
			marketType := firstString(x, "marketType", "market_type")
			if base == "" || quote == "" {
				b, q, ok := parseSymbolLocal(sym)
				if !ok {
					continue
				}
				base, quote = b, q
			}
			out = append(out, exchange.Symbol{Symbol: sym, Base: base, Quote: quote, MarketType: marketType})
		default:
			continue
		}
	}
	if len(out) == 0 {
		return nil, errors.New("exchangeInfo: no symbols parsed")
	}

	return out, nil
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && v != "" {
			return v
		}
	}

	return ""
}

func parseSymbolLocal(sym string) (base, quote string, ok bool) {
	s := strings.TrimSpace(sym)
	if s == "" {
		return "", "", false
	}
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

	return "", "", false
}

func (c *Client) getAllBookTickers(ctx context.Context) ([]exchange.BookTicker, error) {
	u := c.restBaseURL + c.bookTickerPath
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, http.NoBody)
	if err != nil {
		return nil, err
	}

	// Возможны ответы как массив, так и объект — парсим гибко.
	b, err := c.doBytes(req)
	if err != nil {
		return nil, err
	}

	// 1) array
	var arr []bookTickerDTO
	if err := json.Unmarshal(b, &arr); err == nil && len(arr) > 0 {
		return mapBookTickers(arr)
	}

	// 2) single object
	var one bookTickerDTO
	if err := json.Unmarshal(b, &one); err == nil && one.Symbol != "" {
		res, _ := mapBookTickers([]bookTickerDTO{one})

		return res, nil
	}

	// 3) map
	var m map[string]bookTickerDTO
	if err := json.Unmarshal(b, &m); err == nil && len(m) > 0 {
		tmp := make([]bookTickerDTO, 0, len(m))
		for _, v := range m {
			tmp = append(tmp, v)
		}

		return mapBookTickers(tmp)
	}

	return nil, errors.New("unexpected bookTicker response shape")
}

func (c *Client) getBookTickerBySymbol(ctx context.Context, symbol string) (exchange.BookTicker, error) {
	u := c.restBaseURL + c.bookTickerPath
	uu, _ := url.Parse(u)
	q := uu.Query()
	q.Set("symbol", symbol)
	uu.RawQuery = q.Encode()

	req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, uu.String(), http.NoBody)
	if reqErr != nil {
		return exchange.BookTicker{}, reqErr
	}

	var dto bookTickerDTO
	if doErr := c.doJSON(req, &dto); doErr != nil {
		return exchange.BookTicker{}, doErr
	}

	out, err := mapBookTickers([]bookTickerDTO{dto})
	if err != nil || len(out) == 0 {
		return exchange.BookTicker{}, errors.New("empty ticker")
	}

	return out[0], nil
}

type bookTickerDTO struct {
	Symbol   string `json:"symbol"`
	BidPrice string `json:"bidPrice"`
	BidQty   string `json:"bidQty"`
	AskPrice string `json:"askPrice"`
	AskQty   string `json:"askQty"`
}

type depthDTO struct {
	LastUpdateID any        `json:"lastUpdateId"`
	Bids         [][]string `json:"bids"`
	Asks         [][]string `json:"asks"`
}

// Предполагаемый бинанс-стиль: GET /api/v1/depth?symbol=...&limit=5.
func (c *Client) getTopFromDepth(ctx context.Context, symbol string) (exchange.BookTicker, error) {
	u := c.restBaseURL + c.depthPath
	uu, _ := url.Parse(u)
	q := uu.Query()
	// На demo depth ожидает symbol в формате exchangeInfo.symbol (например ETH/USD_LEVERAGE).
	q.Set("symbol", symbol)
	q.Set("limit", "5")
	uu.RawQuery = q.Encode()

	req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, uu.String(), http.NoBody)
	if reqErr != nil {
		return exchange.BookTicker{}, reqErr
	}

	b, doBytesErr := c.doBytes(req)
	if doBytesErr != nil {
		return exchange.BookTicker{}, doBytesErr
	}

	var dto depthDTO
	if unmarshalErr := json.Unmarshal(b, &dto); unmarshalErr != nil {
		// fallback: иногда bids/asks как [][]any
		var raw struct {
			Bids [][]any `json:"bids"`
			Asks [][]any `json:"asks"`
		}
		if err2 := json.Unmarshal(b, &raw); err2 != nil {
			return exchange.BookTicker{}, err2
		}
		dto.Bids = any2str2(raw.Bids)
		dto.Asks = any2str2(raw.Asks)
	}

	if len(dto.Bids) == 0 || len(dto.Asks) == 0 || len(dto.Bids[0]) < 2 || len(dto.Asks[0]) < 2 {
		return exchange.BookTicker{}, errors.New("depth missing bids/asks")
	}

	bp, err := strconv.ParseFloat(dto.Bids[0][0], 64)
	if err != nil {
		return exchange.BookTicker{}, err
	}
	bq, _ := strconv.ParseFloat(dto.Bids[0][1], 64)
	ap, err := strconv.ParseFloat(dto.Asks[0][0], 64)
	if err != nil {
		return exchange.BookTicker{}, err
	}
	aq, _ := strconv.ParseFloat(dto.Asks[0][1], 64)

	return exchange.BookTicker{
		Symbol:    symbol, // сохраняем исходное имя символа (с суффиксом), чтобы совпадало с universe
		BidPrice:  bp,
		BidQty:    bq,
		AskPrice:  ap,
		AskQty:    aq,
		Timestamp: time.Now(),
	}, nil
}

func normalizeMarketSymbol(sym string) string {
	s := strings.TrimSpace(sym)
	if s == "" {
		return s
	}
	if i := strings.IndexByte(s, '_'); i > 0 {
		return s[:i]
	}

	return s
}

func any2str2(in [][]any) [][]string {
	out := make([][]string, 0, len(in))
	for _, row := range in {
		if len(row) < 2 {
			continue
		}
		a := fmt.Sprint(row[0])
		b := fmt.Sprint(row[1])
		out = append(out, []string{a, b})
	}

	return out
}

func mapBookTickers(in []bookTickerDTO) ([]exchange.BookTicker, error) {
	out := make([]exchange.BookTicker, 0, len(in))
	now := time.Now()
	for _, t := range in {
		bp, err := strconv.ParseFloat(t.BidPrice, 64)
		if err != nil {
			continue
		}
		ap, err := strconv.ParseFloat(t.AskPrice, 64)
		if err != nil {
			continue
		}
		bq, _ := strconv.ParseFloat(t.BidQty, 64)
		aq, _ := strconv.ParseFloat(t.AskQty, 64)
		out = append(out, exchange.BookTicker{
			Symbol:    t.Symbol,
			BidPrice:  bp,
			BidQty:    bq,
			AskPrice:  ap,
			AskQty:    aq,
			Timestamp: now,
		})
	}
	if len(out) == 0 {
		return nil, errors.New("no tickers parsed")
	}

	return out, nil
}

func (c *Client) doJSON(req *http.Request, out any) error {
	b, err := c.doBytes(req)
	if err != nil {
		return err
	}

	return json.Unmarshal(b, out)
}

func (c *Client) doBytes(req *http.Request) ([]byte, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close() //nolint:errcheck

	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &HTTPError{Status: resp.StatusCode, URL: req.URL.String(), Body: string(b)}
	}

	return b, nil
}

type HTTPError struct {
	Status int
	URL    string
	Body   string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("dzengi http %d %s: %s", e.Status, e.URL, e.Body)
}

// Signed helpers (понадобится для live позже; оставляем тут, чтобы не размазывать по проекту).
//
//nolint:unused
func signHMACSHA256(queryString, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(queryString))

	return hex.EncodeToString(mac.Sum(nil))
}
