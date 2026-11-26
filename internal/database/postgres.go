// Package database is the connection to PostgreSQL: the pool, the transactions and the migrations.
//
// Adapted from go-blueprint's database service, with three changes: pgxpool instead of
// database/sql (the gateway needs pgx transactions, FOR UPDATE and SKIP LOCKED), one URL
// instead of six variables, and no singleton, log.Fatal or Service interface: the caller
// gets a *pgxpool.Pool, owns it and closes it.
package database

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	maxConns        = 10
	maxConnIdleTime = 5 * time.Minute
	connectTimeout  = 5 * time.Second
	pingTimeout     = time.Second
)

// Open creates the pool and pings the database, so a wrong URL or a database that is down
// fails at startup instead of on the first request.
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		// pgx's message can repeat the URL, password included: never wrap it.
		return nil, fmt.Errorf("postgres: URL de conexão inválida")
	}
	cfg.MaxConns = maxConns
	cfg.MaxConnIdleTime = maxConnIdleTime

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("postgres: criar o pool: %w", err)
	}

	pingCtx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("postgres: sem conexão com %s/%s: %w", cfg.ConnConfig.Host, cfg.ConnConfig.Database, err)
	}
	return pool, nil
}

// Ping checks the database with a short timeout. Used by the health check.
func Ping(ctx context.Context, pool *pgxpool.Pool) error {
	ctx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	return pool.Ping(ctx)
}
