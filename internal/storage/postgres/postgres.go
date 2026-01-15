// Package postgres provides PostgreSQL storage implementation for the application.
package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"trader/internal/arb"
	"trader/internal/exchange"
	"trader/internal/execution"
	"trader/internal/marketdata"
)

type Store struct {
	pool *pgxpool.Pool
}

func New(ctx context.Context, dsn string) (*Store, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, err
	}

	return &Store{pool: pool}, nil
}

func (s *Store) Close() {
	if s.pool != nil {
		s.pool.Close()
	}
}

func (s *Store) EnsureSchema(ctx context.Context) error {
	ddl := []string{
		`create table if not exists exchange_symbol_snapshots(
			exchange text primary key,
			fetched_at timestamptz not null,
			symbols_json jsonb not null
		);`,

		`create table if not exists tickers(
			id bigserial primary key,
			ts timestamptz not null,
			symbol text not null,
			bid_price double precision not null,
			bid_qty double precision not null,
			ask_price double precision not null,
			ask_qty double precision not null
		);`,
		`create index if not exists tickers_symbol_ts on tickers(symbol, ts desc);`,

		`create table if not exists opportunities(
			id bigserial primary key,
			ts timestamptz not null,
			tri_a text not null,
			tri_b text not null,
			tri_c text not null,
			start_asset text not null,
			start_amt double precision not null,
			end_amt double precision not null,
			profit_bps double precision not null,
			legs_json jsonb not null
		);`,
		`create index if not exists opportunities_ts on opportunities(ts desc);`,

		`create table if not exists simulations(
			id bigserial primary key,
			ts timestamptz not null,
			tri_a text not null,
			tri_b text not null,
			tri_c text not null,
			start_asset text not null,
			start_amt double precision not null,
			end_amt double precision not null,
			profit_bps double precision not null,
			details_json jsonb not null
		);`,
		`create index if not exists simulations_ts on simulations(ts desc);`,
	}

	for _, q := range ddl {
		if _, err := s.pool.Exec(ctx, q); err != nil {
			return err
		}
	}

	return nil
}

func (s *Store) LoadExchangeSymbolsSnapshot(ctx context.Context, ex string) (
	fetchedAt time.Time, symbols []exchange.Symbol, ok bool, err error,
) {
	var b []byte
	row := s.pool.QueryRow(ctx, `select fetched_at, symbols_json from exchange_symbol_snapshots where exchange=$1`, ex)
	if err := row.Scan(&fetchedAt, &b); err != nil {
		// no rows -> ok=false
		return time.Time{}, nil, false, nil
	}
	if err := json.Unmarshal(b, &symbols); err != nil {
		return time.Time{}, nil, false, err
	}

	return fetchedAt, symbols, true, nil
}

func (s *Store) SaveExchangeSymbolsSnapshot(
	ctx context.Context, ex string, fetchedAt time.Time, symbols []exchange.Symbol,
) error {
	if ex == "" {
		return errors.New("exchange is empty")
	}
	b, err := json.Marshal(symbols)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx,
		`insert into exchange_symbol_snapshots(exchange, fetched_at, symbols_json)
		 values($1,$2,$3)
		 on conflict(exchange) do update set fetched_at=excluded.fetched_at, symbols_json=excluded.symbols_json`,
		ex, fetchedAt, b,
	)

	return err
}

func (s *Store) InsertTicker(ctx context.Context, t marketdata.BookTicker) error {
	_, err := s.pool.Exec(ctx,
		`insert into tickers(ts, symbol, bid_price, bid_qty, ask_price, ask_qty)
		 values($1,$2,$3,$4,$5,$6)`,
		t.Timestamp, t.Symbol, t.BidPrice, t.BidQty, t.AskPrice, t.AskQty,
	)

	return err
}

//nolint:gocritic
func (s *Store) InsertOpportunity(ctx context.Context, op arb.Opportunity) error {
	b, _ := json.Marshal(op)
	_, err := s.pool.Exec(ctx,
		`insert into opportunities(ts, tri_a, tri_b, tri_c, start_asset, start_amt, end_amt, profit_bps, legs_json)
		 values($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		op.Timestamp, op.Triangle.A, op.Triangle.B, op.Triangle.C, op.StartAsset, op.StartAmt, op.EndAmt, op.ProfitBps, b,
	)

	return err
}

//nolint:gocritic
func (s *Store) InsertSimulation(ctx context.Context, sim execution.Simulation) error {
	b, _ := json.Marshal(sim)
	_, err := s.pool.Exec(ctx,
		`insert into simulations(ts, tri_a, tri_b, tri_c, start_asset, start_amt, end_amt, profit_bps, details_json)
		 values($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		sim.Timestamp, sim.Triangle.A, sim.Triangle.B, sim.Triangle.C,
		sim.StartAsset, sim.StartAmt, sim.EndAmt, sim.ProfitBps, b,
	)

	return err
}

type OpportunityRow struct {
	Timestamp time.Time
	TriA      string
	TriB      string
	TriC      string
	ProfitBps float64
	StartAmt  float64
	EndAmt    float64
}

//nolint:dupl
func (s *Store) ListLatestOpportunities(ctx context.Context, limit int) ([]OpportunityRow, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx,
		`select ts, tri_a, tri_b, tri_c, profit_bps, start_amt, end_amt
		 from opportunities
		 order by ts desc
		 limit $1`, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]OpportunityRow, 0, limit)
	for rows.Next() {
		var r OpportunityRow
		if err := rows.Scan(&r.Timestamp, &r.TriA, &r.TriB, &r.TriC, &r.ProfitBps, &r.StartAmt, &r.EndAmt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}

	return out, rows.Err()
}

type SimulationRow struct {
	Timestamp time.Time
	TriA      string
	TriB      string
	TriC      string
	ProfitBps float64
	StartAmt  float64
	EndAmt    float64
}

//nolint:dupl
func (s *Store) ListLatestSimulations(ctx context.Context, limit int) ([]SimulationRow, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx,
		`select ts, tri_a, tri_b, tri_c, profit_bps, start_amt, end_amt
		 from simulations
		 order by ts desc
		 limit $1`, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]SimulationRow, 0, limit)
	for rows.Next() {
		var r SimulationRow
		if err := rows.Scan(&r.Timestamp, &r.TriA, &r.TriB, &r.TriC, &r.ProfitBps, &r.StartAmt, &r.EndAmt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}

	return out, rows.Err()
}

type TickerRow struct {
	Timestamp time.Time
	Symbol    string
	BidPrice  float64
	AskPrice  float64
}

func (s *Store) ListLatestTickers(ctx context.Context, limit int) ([]TickerRow, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.pool.Query(ctx,
		`select ts, symbol, bid_price, ask_price
		 from tickers
		 order by ts desc
		 limit $1`, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]TickerRow, 0, limit)
	for rows.Next() {
		var r TickerRow
		if err := rows.Scan(&r.Timestamp, &r.Symbol, &r.BidPrice, &r.AskPrice); err != nil {
			return nil, err
		}
		out = append(out, r)
	}

	return out, rows.Err()
}
