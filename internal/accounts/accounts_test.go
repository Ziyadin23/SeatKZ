package accounts_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Ziyadin23/SeatKZ/internal/accounts"
	"github.com/Ziyadin23/SeatKZ/internal/testdb"
)

func TestTheUsernameFollowsTelegramAndTheNameDoesNot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := accounts.New(testdb.New(t))

	first, err := s.UpsertTelegramUser(ctx, 42, "dana", "Dana")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Rename(ctx, first.ID, "Dana Serik"); err != nil {
		t.Fatal(err)
	}
	again, err := s.UpsertTelegramUser(ctx, 42, "dana_s", "Danochka")
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != first.ID || again.TelegramID != 42 || again.Name != "Dana Serik" || again.TelegramUsername != "dana_s" {
		t.Errorf("%+v", again)
	}
	if gone, _ := s.UpsertTelegramUser(ctx, 42, "", "Dana"); gone.TelegramUsername != "" {
		t.Errorf("username stayed: %q", gone.TelegramUsername)
	}
}

func TestATelegramNameIsMadeToFit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := accounts.New(testdb.New(t))
	for i, test := range []struct{ name, want string }{
		{strings.Repeat("ә", 129), strings.Repeat("ә", 100)},
		{strings.Repeat("a", 99) + " b", strings.Repeat("a", 99)},
		{"   ", "Student"},
		{"a\x00b\xff", "ab"},
	} {
		u, err := s.UpsertTelegramUser(ctx, int64(i+1), "", test.name)
		if err != nil || u.Name != test.want {
			t.Errorf("%q became %q: %v", test.name, u.Name, err)
		}
	}
}

func TestDevelopmentUsers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := accounts.New(testdb.New(t))
	dev := func(name string) accounts.User {
		t.Helper()
		u, err := s.UpsertDevUser(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}

	dana, again, other := dev("Dana"), dev(" Dana "), dev("dana")
	if dana.ID != again.ID || dana.TelegramID != again.TelegramID {
		t.Error("the same name is two people")
	}
	if dana.ID == other.ID {
		t.Error("two names are one person")
	}
	// Real Telegram ids are positive, so these can't collide with them.
	for _, u := range []accounts.User{dana, other} {
		if u.TelegramID >= 0 {
			t.Errorf("%s has Telegram id %d", u.Name, u.TelegramID)
		}
	}
	for _, name := range []string{"", "  ", strings.Repeat("a", 101), "a\x00"} {
		if _, err := s.UpsertDevUser(ctx, name); !errors.Is(err, accounts.ErrInvalidName) {
			t.Errorf("%q: %v", name, err)
		}
		if _, err := s.Rename(ctx, dana.ID, name); !errors.Is(err, accounts.ErrInvalidName) {
			t.Errorf("rename to %q: %v", name, err)
		}
	}
	if _, err := s.Rename(ctx, uuid.New(), "Nobody"); !errors.Is(err, accounts.ErrNoUser) {
		t.Errorf("unknown user: %v", err)
	}
}

func TestSessions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pool := testdb.New(t)
	s := accounts.New(pool)
	dana, err := s.UpsertDevUser(ctx, "Dana")
	if err != nil {
		t.Fatal(err)
	}
	login := func() string {
		t.Helper()
		token, err := s.CreateSession(ctx, dana.ID)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}

	phone, laptop := login(), login()
	if u, err := s.UserBySession(ctx, phone); err != nil || u != dana {
		t.Errorf("%+v %v", u, err)
	}
	if err := s.DeleteSession(ctx, phone); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UserBySession(ctx, phone); !errors.Is(err, accounts.ErrNoSession) {
		t.Errorf("after logout: %v", err)
	}
	if _, err := s.UserBySession(ctx, laptop); err != nil {
		t.Errorf("the other session ended too: %v", err)
	}

	if _, err := pool.Exec(ctx, `UPDATE sessions SET expires_at = now()`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UserBySession(ctx, laptop); !errors.Is(err, accounts.ErrNoSession) {
		t.Errorf("expired: %v", err)
	}
	login() // clears out what has expired
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM sessions`).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d sessions left: %v", n, err)
	}
	if err := s.DeleteSession(ctx, "not a token"); err != nil {
		t.Error(err)
	}
}
