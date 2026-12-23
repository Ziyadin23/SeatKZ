package accounts_test

import (
	"context"
	"sync"
	"testing"

	"github.com/Ziyadin23/SeatKZ/internal/accounts"
	"github.com/Ziyadin23/SeatKZ/internal/testdb"
)

func TestAUsernameBelongsToWhoeverLoggedInWithItLast(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pool := testdb.New(t)
	s := accounts.New(pool)
	login := func(telegramID int64, username string) {
		t.Helper()
		u, err := s.UpsertTelegramUser(ctx, telegramID, username, "Someone")
		if err != nil || u.TelegramUsername != username {
			t.Fatalf("%+v %v", u, err)
		}
	}
	// holders lists the Telegram ids that have a username, in any case.
	holders := func(username string) (ids []int64) {
		t.Helper()
		err := pool.QueryRow(ctx, `SELECT coalesce(array_agg(telegram_id ORDER BY telegram_id), '{}')
			FROM users WHERE lower(telegram_username) = lower($1)`, username).Scan(&ids)
		if err != nil {
			t.Fatal(err)
		}
		return ids
	}

	login(1, "dana")
	login(2, "Dana")
	if got := holders("dana"); len(got) != 1 || got[0] != 2 {
		t.Errorf("holders of dana: %v", got)
	}
	// Logging in again with your own name keeps it.
	login(2, "Dana")
	if got := holders("dana"); len(got) != 1 || got[0] != 2 {
		t.Errorf("holders of dana: %v", got)
	}
	// Someone without a username takes nothing from others who have none.
	login(3, "")
	login(4, "")
	if got := holders("dana"); len(got) != 1 {
		t.Errorf("holders of dana: %v", got)
	}
}

// A login must never fail because of a username: not when many claim one at once,
// nor when two people have swapped theirs.
func TestLoginsDoNotFailOverUsernames(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pool := testdb.New(t)
	s := accounts.New(pool)
	atOnce := func(logins map[int64]string) {
		var wg sync.WaitGroup
		for id, username := range logins {
			wg.Go(func() {
				if _, err := s.UpsertTelegramUser(ctx, id, username, "Someone"); err != nil {
					t.Errorf("login %d as %s: %v", id, username, err)
				}
			})
		}
		wg.Wait()
	}

	same := map[int64]string{}
	for id := range int64(40) {
		same[id+1] = "captain"
	}
	for range 5 {
		atOnce(same)
		var holders int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM users WHERE telegram_username = 'captain'`).
			Scan(&holders); err != nil || holders > 1 {
			t.Fatalf("%d people hold one username: %v", holders, err)
		}
	}
	for i := range 20 {
		a, b := "left", "right"
		if i%2 == 1 {
			a, b = b, a
		}
		atOnce(map[int64]string{101: a, 102: b})
	}
}
