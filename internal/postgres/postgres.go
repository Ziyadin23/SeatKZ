// Package postgres opens the connection pool and brings the schema up to date.
package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/Ziyadin23/SeatKZ/migrations"
)

// Open returns a pool of at most maxConns connections. It doesn't connect yet: the
// first query does.
func Open(ctx context.Context, url string, maxConns int32) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parse database URL: %w", err)
	}
	cfg.MaxConns = maxConns
	cfg.ConnConfig.ConnectTimeout = 5 * time.Second

	params := cfg.ConnConfig.RuntimeParams
	// The server gives up on a statement, including one waiting for a row lock, so
	// a pile-up ends in errors instead of requests that hang forever.
	params["statement_timeout"] = "10s"
	// A transaction that holds an event's lock and then stalls would stop every
	// registration for that event. PostgreSQL ends it instead.
	params["idle_in_transaction_session_timeout"] = "10s"
	if params["application_name"] == "" {
		params["application_name"] = "seatkz"
	}

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create connection pool: %w", err)
	}
	return pool, nil
}

// migrationLock is an advisory lock number. Its value means nothing; every process
// only has to use the same one.
const migrationLock int64 = 0x5ea7_0001

// Migrate applies the migrations that haven't run yet. Two processes may call it at
// once: the second waits for the first and then finds nothing left to do.
//
// It takes a URL and not a pool because a migration, and the wait for another
// process's migration, may rightly take longer than a request's statement_timeout.
func Migrate(ctx context.Context, url string) error {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return fmt.Errorf("parse database URL: %w", err)
	}
	db := stdlib.OpenDB(*cfg)
	// Closing db ends the session below, which releases the lock even after an error.
	defer db.Close()

	lock, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("connect to the database: %w", err)
	}
	defer lock.Close()
	// Our own lock rather than goose's: goose reads and creates its version table
	// before it takes its lock, and it polls for the lock every five seconds.
	if _, err := lock.ExecContext(ctx, "SELECT pg_advisory_lock($1)", migrationLock); err != nil {
		return fmt.Errorf("wait for other migrations: %w", err)
	}

	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		return fmt.Errorf("read migrations: %w", err)
	}
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}
	return nil
}
