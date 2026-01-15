package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"trader/internal/arb"
	"trader/internal/config"
	"trader/internal/exchange"
	"trader/internal/exchange/dzengi"
	"trader/internal/execution"
	"trader/internal/marketdata"
	"trader/internal/storage/postgres"
	"trader/internal/web"
)

func main() {
	var cfgPath string
	flag.StringVar(&cfgPath, "config", "configs/config.yaml", "path to config yaml")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, loadErr := config.Load(cfgPath)
	if loadErr != nil {
		logger.Error("config load failed", "err", loadErr)
		os.Exit(1) //nolint:gocritic // early exit before defer setup
	}

	store, connectErr := postgres.New(ctx, cfg.Storage.PostgresDSN)
	if connectErr != nil {
		logger.Error("postgres connect failed", "err", connectErr)
		os.Exit(1)
	}
	defer store.Close()

	if schemaErr := store.EnsureSchema(ctx); schemaErr != nil {
		logger.Error("postgres ensure schema failed", "err", schemaErr)
		os.Exit(1)
	}

	ex := dzengi.New(dzengi.Config{
		RestBaseURL:  cfg.Dzengi.RestBaseURL,
		APIKey:       cfg.Dzengi.APIKey,
		APISecret:    cfg.Dzengi.APISecret,
		RecvWindowMS: cfg.Dzengi.RecvWindowMS,
		Logger:       logger.With("component", "dzengi"),
	})

	// 1) symbols snapshot (не чаще 1 раза в сутки)
	exName := ex.Name()
	fetchedAt, symbols, ok, err := store.LoadExchangeSymbolsSnapshot(ctx, exName)
	if err != nil {
		logger.Warn("load symbols snapshot failed", "err", err)
	}
	needRefresh := true
	if ok && time.Since(fetchedAt) < 24*time.Hour && len(symbols) > 0 {
		needRefresh = false
		logger.Info("using cached symbols snapshot", "exchange", exName, "fetchedAt", fetchedAt, "symbols", len(symbols))
	}
	if needRefresh {
		logger.Info("refreshing symbols from exchangeInfo", "exchange", exName)
		symbols, err = ex.ListSymbols(ctx)
		if err != nil {
			logger.Error("list symbols failed", "err", err)
			os.Exit(1)
		}
		fetchedAt = time.Now()
		if err := store.SaveExchangeSymbolsSnapshot(ctx, exName, fetchedAt, symbols); err != nil {
			logger.Warn("save symbols snapshot failed", "err", err)
		}
		logger.Info("symbols refreshed", "exchange", exName, "symbols", len(symbols))
	}

	// 2) автогенерация universe: все осмысленные треугольники + нужные symbols для marketdata
	useLev := cfg.UseLeveragePairs()
	filtered := filterSymbolsByLeverage(symbols, useLev)
	autoSymbols, triangles := arb.BuildUniverse(filtered)
	logger.Info("universe built", "marketSymbols", len(autoSymbols), "triangles", len(triangles))

	cache := marketdata.NewCache()
	md := marketdata.NewService(marketdata.ServiceConfig{
		Adapter:      ex,
		Symbols:      autoSymbols,
		PollInterval: cfg.DzengiPollInterval(),
		Cache:        cache,
		Logger:       logger.With("component", "marketdata"),
	})

	engine := arb.NewEngine(cache, arb.EngineConfig{
		MinProfitBps: cfg.Arb.MinProfitBps,
		SlippageBps:  cfg.Arb.SlippageBps,
		TakerFeeBps:  cfg.Arb.TakerFeeBps,
		StartAmount:  cfg.Arb.StartAmount,
		Triangles:    triangles,
		Logger:       logger.With("component", "arb"),
	})

	paper := execution.NewPaper(execution.PaperConfig{
		SlippageBps: cfg.Arb.SlippageBps,
		TakerFeeBps: cfg.Arb.TakerFeeBps,
		Logger:      logger.With("component", "paper"),
	})

	hub := web.NewHub(logger.With("component", "webhub"))

	// fanout: arb opportunities -> hub + storage + paper journal
	engine.OnOpportunity(func(op arb.Opportunity) {
		hub.PublishOpportunity(op)
		_ = store.InsertOpportunity(context.Background(), op) // best-effort

		// paper sim is also best-effort for MVP
		if sim, ok := paper.Simulate(op); ok {
			hub.PublishSimulation(sim)
			_ = store.InsertSimulation(context.Background(), sim)
		}
	})

	// fanout: market updates -> hub + storage
	md.OnUpdate(func(u marketdata.BookTicker) {
		hub.PublishTicker(u)
		_ = store.InsertTicker(context.Background(), u)
	})

	srv := web.NewServer(web.ServerConfig{
		Addr:             cfg.HTTP.Addr,
		Store:            store,
		Hub:              hub,
		MarketData:       md,
		Engine:           engine,
		AllSymbols:       symbols,
		UseLeveragePairs: useLev,
		Logger:           logger.With("component", "http"),
	})

	go md.Run(ctx)
	go engine.Run(ctx)
	go func() {
		if err := srv.Run(ctx); err != nil {
			logger.Error("http server failed", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	logger.Info("shutdown")
}

func filterSymbolsByLeverage(all []exchange.Symbol, useLeverage bool) []exchange.Symbol {
	if useLeverage {
		return all
	}
	out := make([]exchange.Symbol, 0, len(all))
	for _, s := range all {
		// если marketType пустой — не отбрасываем (на всякий случай)
		if s.MarketType == "" || !strings.EqualFold(s.MarketType, "LEVERAGE") {
			out = append(out, s)
		}
	}

	return out
}
