// O pacote database é a conexão com o PostgreSQL: o pool, as transações e as migrations.
//
// Adaptado do serviço de banco do go-blueprint, com três mudanças: pgxpool no lugar do
// database/sql (o gateway precisa das transações do pgx, de FOR UPDATE e SKIP LOCKED),
// uma URL no lugar de seis variáveis, e nada de singleton, log.Fatal ou interface
// Service: quem chama recebe um *pgxpool.Pool, é dono dele e o fecha.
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

// Open cria o pool e faz um ping no banco: uma URL errada ou um banco fora do ar falha
// na partida, e não na primeira requisição.
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		// A mensagem do pgx pode repetir a URL, com a senha: nunca embrulhe esse erro.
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

// Ping confere o banco com um tempo curto. Usado pelo healthcheck.
func Ping(ctx context.Context, pool *pgxpool.Pool) error {
	ctx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	return pool.Ping(ctx)
}
