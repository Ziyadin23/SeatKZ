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

func TestAnUnchangedUserIsOnlyRead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pool := testdb.New(t)
	s := accounts.New(pool)
	for _, username := range []string{"dana", ""} {
		first, err := s.UpsertTelegramUser(ctx, 42, username, "Dana")
		if err != nil {
			t.Fatal(err)
		}
		// PostgreSQL gives a row a new xmin whenever it is written.
		var before, after string
		if err := pool.QueryRow(ctx, `SELECT xmin::text FROM users`).Scan(&before); err != nil {
			t.Fatal(err)
		}
		again, err := s.UpsertTelegramUser(ctx, 42, username, "Danochka")
		if err != nil || again != first {
			t.Errorf("%+v, want %+v: %v", again, first, err)
		}
		if err := pool.QueryRow(ctx, `SELECT xmin::text FROM users`).Scan(&after); err != nil {
			t.Fatal(err)
		}
		if after != before {
			t.Errorf("username %q: the row was written again", username)
		}
	}
}

// Taking a username away from its last holder is a statement of its own. If the
// program died before it, the next visit makes up for it, even though nothing about
// the visitor has changed: an organizer is added by username.
func TestAUsernameIsNotLeftWithTwoPeople(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pool := testdb.New(t)
	s := accounts.New(pool)
	for _, id := range []int64{41, 42} {
		if _, err := s.UpsertTelegramUser(ctx, id, "dana", "Dana"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET telegram_username = 'Dana' WHERE telegram_id = 41`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertTelegramUser(ctx, 42, "dana", "Dana"); err != nil {
		t.Fatal(err)
	}
	var holder int64
	if err := pool.QueryRow(ctx, `SELECT sum(telegram_id) FROM users WHERE lower(telegram_username) = 'dana'`).Scan(&holder); err != nil || holder != 42 {
		t.Errorf("held by %d, want 42: %v", holder, err)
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
		{"Dana\n\x1bSerik", "Dana Serik"},
		{" Dana\t \u00a0Serik\r\n", "Dana Serik"},
		{"a \x00 b", "a b"},
		{"\u200b\u2060 \u3164", "Student"},
		{strings.Repeat("\u200b", 100) + "Dana", "Student"},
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

// Names in the scripts people here write, joined emoji among them, are kept as
// they are. What nobody could see at the door is not a name.
func TestWhatCountsAsAName(t *testing.T) {
	t.Parallel()
	for _, name := range []string{
		"Әлия Қайратқызы", "Даниил", "محمد", "\u200fדוד\u200f", "می\u200cروم", "क्षिति",
		"👨\u200d👩\u200d👧", "❤\ufe0f", "🏴\U000e0067\U000e0062\U000e0065\U000e006e\U000e0067\U000e007f", "🇰🇿", "7",
		// Invisible characters beside visible ones do no harm, and taking them out
		// would break emoji like those above.
		"\u200bDana",
	} {
		if got, err := accounts.CleanName("  " + name + " "); err != nil || got != name {
			t.Errorf("%q became %q: %v", name, got, err)
		}
	}
	// One space between words is all that white space becomes, so that nobody is
	// refused for a tab they can't see.
	for _, name := range []string{"Dana  Serik", "Dana\tSerik", "Dana\r\nSerik", "Dana\u00a0Serik", "Dana\u2028Serik"} {
		if got, err := accounts.CleanName(name); err != nil || got != "Dana Serik" {
			t.Errorf("%q became %q: %v", name, got, err)
		}
	}
	for what, name := range map[string]string{
		"nothing": "", "spaces": "  \t\n", "zero-width spaces": "\u200b\u200b", "a joiner": "\u200d",
		"a byte order mark": "\ufeff", "a soft hyphen": "\u00ad", "a lone accent": "\u0301",
		"a lone variation selector": "\ufe0f", "a Hangul filler": "\u3164", "a blank of braille": "\u2800",
		"an escape": "Dana\x1bSerik", "a zero byte": "a\x00b", "a broken character": "a\xff",
	} {
		if got, err := accounts.CleanName(name); !errors.Is(err, accounts.ErrInvalidName) {
			t.Errorf("%s was taken as %q: %v", what, got, err)
		}
	}
}
