package testdb

import (
	"context"
	"strings"
	"testing"
)

func TestEachTestGetsItsOwnMigratedDatabase(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	one, two := New(t), New(t)

	if _, err := one.Exec(ctx, `INSERT INTO users (telegram_id, name) VALUES (1, 'Dana')`); err != nil {
		t.Fatal(err)
	}
	var names [2]string
	var users int
	if err := one.QueryRow(ctx, `SELECT current_database()`).Scan(&names[0]); err != nil {
		t.Fatal(err)
	}
	if err := two.QueryRow(ctx, `SELECT current_database(), (SELECT count(*) FROM users)`).Scan(&names[1], &users); err != nil {
		t.Fatal(err)
	}
	if names[0] == names[1] || users != 0 {
		t.Errorf("databases %v, the second sees %d users", names, users)
	}
}

func TestTheDatabaseIsDroppedAfterTheTest(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var name string
	t.Run("uses a database", func(t *testing.T) {
		if err := New(t).QueryRow(ctx, `SELECT current_database()`).Scan(&name); err != nil {
			t.Fatal(err)
		}
	})
	var exists bool
	err := New(t).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, name).Scan(&exists)
	if err != nil || exists {
		t.Errorf("%s still exists: %v %v", name, exists, err)
	}
}

func TestNoPostgresSaysHowToStartIt(t *testing.T) {
	t.Parallel()
	_, err := ensureTemplate(context.Background(), "postgres://seatkz:seatkz@127.0.0.1:1/seatkz")
	if err == nil || !strings.Contains(err.Error(), "podman compose up -d") {
		t.Errorf("got %v", err)
	}
}
