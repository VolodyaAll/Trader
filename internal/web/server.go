// Package web provides web server functionality for the application.
package web

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"trader/internal/arb"
	"trader/internal/exchange"
	"trader/internal/marketdata"
	"trader/internal/storage/postgres"
)

type ServerConfig struct {
	Addr string

	Store *postgres.Store
	Hub   *Hub

	MarketData *marketdata.Service
	Engine     *arb.Engine

	AllSymbols       []exchange.Symbol
	UseLeveragePairs bool

	Logger *slog.Logger
}

type Server struct {
	addr string
	log  *slog.Logger

	store *postgres.Store
	hub   *Hub

	md     *marketdata.Service
	engine *arb.Engine

	allSymbols       []exchange.Symbol
	useLeveragePairs bool

	tpl *template.Template
}

//nolint:gocritic
func NewServer(cfg ServerConfig) *Server {
	l := cfg.Logger
	if l == nil {
		l = slog.Default()
	}
	addr := cfg.Addr
	if addr == "" {
		addr = ":8080"
	}

	tpl := template.Must(template.New("base").ParseFS(templatesFS, "templates/*.html"))

	return &Server{
		addr:             addr,
		log:              l,
		store:            cfg.Store,
		hub:              cfg.Hub,
		md:               cfg.MarketData,
		engine:           cfg.Engine,
		allSymbols:       cfg.AllSymbols,
		useLeveragePairs: cfg.UseLeveragePairs,
		tpl:              tpl,
	}
}

func (s *Server) Run(ctx context.Context) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleDashboard)
	mux.HandleFunc("/history", s.handleHistory)
	mux.HandleFunc("/settings", s.handleSettings)
	mux.HandleFunc("/events", s.handleEvents)

	srv := &http.Server{
		Addr:              s.addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		<-ctx.Done()
		ctx2, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx2)
	}()

	s.log.Info("http listen", "addr", s.addr)
	err := srv.ListenAndServe()
	if err == http.ErrServerClosed {
		return nil
	}

	return err
}

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	tickers, opps, sims := s.hub.Snapshot()

	data := map[string]any{
		"Tickers": tickers,
		"Opps":    opps,
		"Sims":    sims,
	}
	_ = s.tpl.ExecuteTemplate(w, "dashboard.html", data)
}

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	opps, _ := s.store.ListLatestOpportunities(ctx, 200)
	sims, _ := s.store.ListLatestSimulations(ctx, 200)
	tickers, _ := s.store.ListLatestTickers(ctx, 200)

	data := map[string]any{
		"OppRows":    opps,
		"SimRows":    sims,
		"TickerRows": tickers,
	}
	_ = s.tpl.ExecuteTemplate(w, "history.html", data)
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cfg := s.engine.ConfigSnapshot()
		data := map[string]any{
			"UseLeveragePairs": s.useLeveragePairs,
			"MinProfitBps":     cfg.MinProfitBps,
			"SlippageBps":      cfg.SlippageBps,
			"TakerFeeBps":      cfg.TakerFeeBps,
			"StartAmount":      cfg.StartAmount,
			"Symbols":          strings.Join(s.md.Symbols(), "\n"),
			"Triangles":        trianglesToText(cfg.Triangles),
		}
		_ = s.tpl.ExecuteTemplate(w, "settings.html", data)

		return

	case http.MethodPost:
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)

			return
		}
		minProfitBps, _ := strconv.Atoi(r.FormValue("min_profit_bps"))
		slippageBps, _ := strconv.Atoi(r.FormValue("slippage_bps"))
		takerFeeBps, _ := strconv.Atoi(r.FormValue("taker_fee_bps"))
		startAmount, _ := strconv.ParseFloat(r.FormValue("start_amount"), 64)

		useLev := r.FormValue("use_leverage_pairs") == "on"
		s.useLeveragePairs = useLev

		// читаем пользовательские symbols и triangles из формы
		symbolsText := r.FormValue("symbols")
		trianglesText := r.FormValue("triangles")

		mdSymbols := splitLines(symbolsText)
		triangles := parseTrianglesText(trianglesText)

		// если пользователь оставил пустыми — генерируем автоматически
		if len(mdSymbols) == 0 || len(triangles) == 0 {
			filtered := filterSymbolsByLeverage(s.allSymbols, useLev)
			autoSymbols, autoTriangles := arb.BuildUniverse(filtered)
			if len(mdSymbols) == 0 {
				mdSymbols = autoSymbols
			}
			if len(triangles) == 0 {
				triangles = autoTriangles
			}
		}

		s.md.UpdateSymbols(mdSymbols)
		s.engine.UpdateConfig(arb.EngineConfig{
			MinProfitBps: minProfitBps,
			SlippageBps:  slippageBps,
			TakerFeeBps:  takerFeeBps,
			StartAmount:  startAmount,
			Triangles:    triangles,
		})

		http.Redirect(w, r, "/settings", http.StatusSeeOther)

		return
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return
	}
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "stream unsupported", http.StatusInternalServerError)

		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch, unsub := s.hub.Subscribe(256)
	defer unsub()

	// initial ping
	fmt.Fprintf(w, "event: ping\ndata: %s\n\n", `{"ok":true}`) //nolint:errcheck
	flusher.Flush()

	enc := func(ev event) {
		b, _ := json.Marshal(ev)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, string(b)) //nolint:errcheck
	}

	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			enc(ev)
			flusher.Flush()
		}
	}
}

func filterSymbolsByLeverage(all []exchange.Symbol, useLeverage bool) []exchange.Symbol {
	if useLeverage {
		return all
	}
	out := make([]exchange.Symbol, 0, len(all))
	for _, s := range all {
		if s.MarketType == "" || !strings.EqualFold(s.MarketType, "LEVERAGE") {
			out = append(out, s)
		}
	}

	return out
}

func splitLines(s string) []string {
	raw := strings.Split(s, "\n")
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		out = append(out, v)
	}

	return out
}

func trianglesToText(tris []arb.Triangle) string {
	var b strings.Builder
	for _, t := range tris {
		b.WriteString(t.A)
		b.WriteString(",")
		b.WriteString(t.B)
		b.WriteString(",")
		b.WriteString(t.C)
		b.WriteString("\n")
	}

	return b.String()
}

func parseTrianglesText(s string) []arb.Triangle {
	lines := splitLines(s)
	out := make([]arb.Triangle, 0, len(lines))
	for _, ln := range lines {
		parts := strings.Split(ln, ",")
		if len(parts) != 3 {
			continue
		}
		a := strings.TrimSpace(parts[0])
		b := strings.TrimSpace(parts[1])
		c := strings.TrimSpace(parts[2])
		if a == "" || b == "" || c == "" {
			continue
		}
		out = append(out, arb.Triangle{A: a, B: b, C: c})
	}

	return out
}
