package postgres_test

import (
	"context"
	"database/sql"
	"sync"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib" // the "pgx" driver for database/sql
	"github.com/pressly/goose/v3"

	"github.com/Ziyadin23/SeatKZ/internal/postgres"
	"github.com/Ziyadin23/SeatKZ/internal/testdb"
	"github.com/Ziyadin23/SeatKZ/migrations"
)

var tables = []string{
	"club_organizers", "clubs", "events", "notifications", "registrations", "sessions", "users",
}

func countTables(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	err := db.QueryRow(`SELECT count(*) FROM pg_tables WHERE schemaname = 'public' AND tablename = ANY($1)`,
		tables).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func open(t *testing.T, url string) *sql.DB {
	t.Helper()
	db, err := sql.Open("pgx", url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestMigrateFromSeveralProcessesAtOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	url := testdb.NewEmpty(t)

	errs := make([]error, 6)
	var wg sync.WaitGroup
	for i := range errs {
		// Each call has connections of its own, as separate processes would.
		wg.Go(func() { errs[i] = postgres.Migrate(ctx, url) })
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
	db := open(t, url)
	if n := countTables(t, db); n != len(tables) {
		t.Errorf("%d of %d tables", n, len(tables))
	}
	var applied int
	if err := db.QueryRow(`SELECT count(*) FROM goose_db_version WHERE version_id = 1`).Scan(&applied); err != nil {
		t.Fatal(err)
	}
	if applied != 1 {
		t.Errorf("migration 1 was applied %d times", applied)
	}
	if err := postgres.Migrate(ctx, url); err != nil {
		t.Errorf("running it again: %v", err)
	}
}

func TestMigrationsGoDownAndUpAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	url := testdb.NewEmpty(t)
	if err := postgres.Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	db := open(t, url)
	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, 0); err != nil {
		t.Fatalf("down: %v", err)
	}
	if n := countTables(t, db); n != 0 {
		t.Errorf("%d tables survived", n)
	}
	if err := postgres.Migrate(ctx, url); err != nil {
		t.Fatalf("up again: %v", err)
	}
}

func TestOpenSetsLimits(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pool, err := postgres.Open(ctx, testdb.NewEmpty(t), 7)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	if n := pool.Config().MaxConns; n != 7 {
		t.Errorf("MaxConns = %d", n)
	}
	for setting, want := range map[string]string{
		"statement_timeout":                   "10s",
		"idle_in_transaction_session_timeout": "10s",
		"application_name":                    "seatkz",
	} {
		var got string
		if err := pool.QueryRow(ctx, "SELECT current_setting($1)", setting).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s = %q, want %q", setting, got, want)
		}
	}
}
