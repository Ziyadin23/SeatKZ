package booking_test

import (
	"errors"
	"flag"
	"fmt"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/Ziyadin23/SeatKZ/internal/booking"
)

var seedFlag = flag.Uint64("seed", 0, "repeat the random choices of an earlier run")

// Many goroutines do whatever occurs to them on a few events. Whatever order that
// happens in, the rules must hold afterwards, and nothing may fail except in the
// ways a user can be refused.
func TestRandomOperations(t *testing.T) {
	t.Parallel()
	seed := *seedFlag
	if seed == 0 {
		seed = rand.Uint64()
	}
	// The choices repeat with the seed; the order the goroutines run in doesn't.
	t.Logf("seed %d (go test -run TestRandomOperations ./internal/booking -args -seed=%d)", seed, seed)

	const workers, stepsEach = 24, 120
	w := newWorld(t)
	users := w.users(30)
	events := []uuid.UUID{w.event(2), w.event(5), w.event(8)}

	var mu sync.Mutex
	var known []booking.Registration // live or since cancelled
	succeeded := map[string]int{}

	var wg sync.WaitGroup
	for worker := range workers {
		wg.Go(func() {
			// Each worker is a process of its own, so that they all meet at the locks.
			service := booking.New(w.pool)
			random := rand.New(rand.NewPCG(seed, uint64(worker)))
			for range stepsEach {
				event := events[random.IntN(len(events))]
				user := users[random.IntN(len(users))]
				mu.Lock()
				var ticket booking.Registration
				if len(known) > 0 {
					ticket = known[random.IntN(len(known))]
				}
				mu.Unlock()

				var op string
				var err error
				var allowed []error
				switch n := random.IntN(100); {
				case n < 40:
					op = "register"
					var reg booking.Registration
					var created bool
					reg, created, err = service.Register(w.ctx, event, user, booking.ChannelWeb)
					if created {
						mu.Lock()
						known = append(known, reg)
						mu.Unlock()
					}
				case n < 62:
					op = "cancel"
					err = service.CancelRegistration(w.ctx, event, user)
					allowed = []error{booking.ErrNotRegistered, booking.ErrAlreadyCheckedIn}
				case n < 72:
					op = "capacity"
					err = service.UpdateEvent(w.ctx, event, booking.EventChanges{Capacity: new(1 + random.IntN(12))})
					allowed = []error{booking.ErrCapacityBelowConfirmed}
				case n < 77:
					op = "move"
					err = service.UpdateEvent(w.ctx, event,
						booking.EventChanges{Location: new(fmt.Sprintf("Room %d", random.IntN(5)))})
				case n < 92:
					op = "check in"
					_, err = service.CheckIn(w.ctx, ticket.EventID, booking.Ticket{RegistrationID: ticket.ID}, w.organizer)
					allowed = []error{booking.ErrOnWaitlist, booking.ErrRegistrationCancelled}
					if ticket.ID == uuid.Nil {
						allowed = []error{booking.ErrEventNotFound}
					}
				default:
					op = "undo"
					err = service.UndoCheckIn(w.ctx, ticket.EventID, ticket.ID)
					if ticket.ID == uuid.Nil {
						allowed = []error{booking.ErrEventNotFound}
					}
				}

				switch {
				case err == nil:
					mu.Lock()
					succeeded[op]++
					mu.Unlock()
				case !slices.ContainsFunc(allowed, func(e error) bool { return errors.Is(err, e) }):
					t.Errorf("%s: %v", op, err)
					return
				}
			}
		})
	}
	wg.Wait()

	for _, event := range events {
		w.checkRules(event)
	}
	// Exactly those who came from the line were told that they got a seat. Someone
	// seated straight away was confirmed by the statement that created them.
	if n := w.number(`
		SELECT count(*) FROM registrations r
		 WHERE (r.confirmed_at IS NOT NULL AND r.confirmed_at <> r.created_at)
		       IS DISTINCT FROM
		       EXISTS (SELECT 1 FROM notifications n WHERE n.registration_id = r.id AND n.kind = 'seat_promoted')`); n > 0 {
		t.Errorf("%d registrations were promoted without a message, or got one without a promotion", n)
	}

	promotions := w.number(`SELECT count(*) FROM notifications WHERE kind = 'seat_promoted'`)
	t.Logf("succeeded: %v, promotions: %d", succeeded, promotions)
	for _, op := range []string{"register", "cancel", "capacity", "move", "check in", "undo"} {
		if succeeded[op] == 0 {
			t.Errorf("%q never succeeded, so this run tested less than it claims", op)
		}
	}
	if promotions == 0 {
		t.Error("nobody was promoted, so this run tested less than it claims")
	}
}
