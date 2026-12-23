// Package testdb gives every test a PostgreSQL database of its own.
//
// Migrating takes a moment, so it happens once, into a template database. Each test
// then gets a copy of the template, which takes milliseconds. Tests can therefore
// run in parallel without seeing each other's rows.
package testdb

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ziyadin23/SeatKZ/internal/postgres"
	"github.com/Ziyadin23/SeatKZ/migrations"
)

// The compose file runs a PostgreSQL for tests here. Its data lives in memory.
const defaultURL = "postgres://seatkz:seatkz@127.0.0.1:5434/seatkz?sslmode=disable"

// New returns a pool on a fresh, migrated database that is dropped when the test
// ends. The pool is as large as the API's default, so tests meet the same waiting.
func New(t testing.TB) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()

	template, err := templateOnce()
	if err != nil {
		t.Fatalf("testdb: %v", err)
	}
	dbURL := create(t, template)
	pool, err := postgres.Open(ctx, dbURL, 20)
	if err != nil {
		t.Fatalf("testdb: %v", err)
	}
	// Cleanups run last-in first-out: the pool closes before the database is dropped.
	t.Cleanup(pool.Close)
	return pool
}

// NewEmpty returns the URL of a fresh database with no tables, for tests of the
// migrations themselves.
func NewEmpty(t testing.TB) string {
	t.Helper()
	return create(t, "template1")
}

// create copies template into a new database and arranges for it to be dropped.
func create(t testing.TB, template string) string {
	t.Helper()
	ctx := context.Background()
	admin, err := connect(ctx, baseURL())
	if err != nil {
		t.Fatalf("testdb: %v", err)
	}
	defer admin.Close(ctx)

	random := make([]byte, 8)
	rand.Read(random)
	name := "seatkz_test_" + hex.EncodeToString(random)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name+" TEMPLATE "+template); err != nil {
		t.Fatalf("testdb: create %s: %v", name, err)
	}
	t.Cleanup(func() {
		admin, err := connect(ctx, baseURL())
		if err != nil {
			t.Errorf("testdb: %v", err)
			return
		}
		defer admin.Close(ctx)
		if _, err := admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("testdb: drop %s: %v", name, err)
		}
	})

	dbURL, err := withDatabase(baseURL(), name)
	if err != nil {
		t.Fatalf("testdb: %v", err)
	}
	return dbURL
}

var templateOnce = sync.OnceValues(func() (string, error) {
	return ensureTemplate(context.Background(), baseURL())
})

// ensureTemplate creates the migrated template database if it isn't there yet and
// returns its name. The name contains a hash of the migrations, so changing one of
// them makes a new template.
func ensureTemplate(ctx context.Context, adminURL string) (string, error) {
	admin, err := connect(ctx, adminURL)
	if err != nil {
		return "", err
	}
	// Ending the session also releases the advisory lock.
	defer admin.Close(ctx)

	hash, err := migrationsHash()
	if err != nil {
		return "", fmt.Errorf("hash migrations: %w", err)
	}
	name := "seatkz_template_" + hash

	// Test binaries run at the same time; only one of them may build the template.
	if _, err := admin.Exec(ctx, "SELECT pg_advisory_lock(hashtext($1))", name); err != nil {
		return "", fmt.Errorf("lock template: %w", err)
	}
	var exists bool
	err = admin.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)", name).Scan(&exists)
	if err != nil {
		return "", fmt.Errorf("look for template: %w", err)
	}
	if exists {
		return name, nil
	}

	// Build under another name and rename at the end, so that a run killed half way
	// never leaves a half-migrated database under the template's name.
	building := name + "_building"
	for _, sql := range []string{
		"DROP DATABASE IF EXISTS " + building + " WITH (FORCE)",
		"CREATE DATABASE " + building,
	} {
		if _, err := admin.Exec(ctx, sql); err != nil {
			return "", fmt.Errorf("create template: %w", err)
		}
	}
	buildingURL, err := withDatabase(adminURL, building)
	if err != nil {
		return "", err
	}
	if err := postgres.Migrate(ctx, buildingURL); err != nil {
		return "", fmt.Errorf("migrate template: %w", err)
	}
	if _, err := admin.Exec(ctx, "ALTER DATABASE "+building+" RENAME TO "+name); err != nil {
		return "", fmt.Errorf("publish template: %w", err)
	}
	return name, nil
}

func migrationsHash() (string, error) {
	files, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		return "", err
	}
	h := sha256.New()
	for _, file := range files {
		content, err := fs.ReadFile(migrations.FS, file)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s %d\n%s", file, len(content), content)
	}
	return hex.EncodeToString(h.Sum(nil)[:8]), nil
}

func baseURL() string {
	if u := os.Getenv("TEST_DATABASE_URL"); u != "" {
		return u
	}
	return defaultURL
}

// connect fails loudly when PostgreSQL isn't there: a test that skips itself would
// look like a test that passed.
func connect(ctx context.Context, dbURL string) (*pgx.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, dbURL)
	if err != nil {
		return nil, fmt.Errorf("can't reach the test PostgreSQL: %w\n"+
			"Start it with `podman compose up -d`, or point TEST_DATABASE_URL at another one", err)
	}
	return conn, nil
}

func withDatabase(dbURL, name string) (string, error) {
	u, err := url.Parse(dbURL)
	if err != nil || u.Scheme == "" {
		return "", fmt.Errorf("TEST_DATABASE_URL must look like postgres://user:password@host:port/database")
	}
	u.Path = "/" + name
	return u.String(), nil
}
