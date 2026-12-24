package booking_test

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ziyadin23/SeatKZ/internal/booking"
)

func TestRegisterGivesSeatsAndThenPlacesInLine(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	event := w.event(2)
	users := w.users(4)

	want := []struct {
		status   booking.RegistrationStatus
		position int
	}{
		{booking.StatusConfirmed, 0},
		{booking.StatusConfirmed, 0},
		{booking.StatusWaitlisted, 1},
		{booking.StatusWaitlisted, 2},
	}
	first := make([]booking.Registration, len(users))
	for i, user := range users {
		reg, created, err := w.booking.Register(w.ctx, event, user, booking.ChannelTelegram)
		if err != nil {
			t.Fatal(err)
		}
		if !created || reg.Status != want[i].status || reg.WaitlistPosition != want[i].position {
			t.Errorf("student %d: got created=%v %s at %d", i, created, reg.Status, reg.WaitlistPosition)
		}
		if hasTicket := reg.TicketCode != uuid.Nil; hasTicket != (reg.Status == booking.StatusConfirmed) {
			t.Errorf("student %d: %s with ticket code %v", i, reg.Status, reg.TicketCode)
		}
		first[i] = reg
	}

	// A second press of the button changes nothing and answers with the same thing.
	for i, user := range users {
		again, created, err := w.booking.Register(w.ctx, event, user, booking.ChannelWeb)
		if err != nil {
			t.Fatal(err)
		}
		if created {
			t.Errorf("student %d was registered twice", i)
		}
		if again.ID != first[i].ID || again.Status != first[i].Status ||
			again.WaitlistPosition != first[i].WaitlistPosition || again.TicketCode != first[i].TicketCode {
			t.Errorf("student %d: repeat gave %+v, first answer was %+v", i, again, first[i])
		}
	}
	e := w.view(event, uuid.Nil)
	if e.ConfirmedCount != 2 || e.WaitlistCount != 2 {
		t.Errorf("counters: %d confirmed, %d waiting", e.ConfirmedCount, e.WaitlistCount)
	}
	if n := w.number(`SELECT count(*) FROM registrations
		 WHERE (status = 'confirmed') <> (confirmed_at IS NOT NULL)`); n != 0 {
		t.Errorf("%d registrations say the wrong thing about when they were confirmed", n)
	}
	// The line of one event doesn't count in another's.
	other := w.event(1)
	w.registerAll(other, users[:2])
	if r := w.view(other, users[1]).Registration; r.WaitlistPosition != 1 {
		t.Errorf("first in another event's line is at %d", r.WaitlistPosition)
	}
	w.checkRules(event)
}

func TestRegisterRefusals(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	users := w.users(2)

	started := w.event(5)
	w.register(started, users[0])
	w.begin(started)

	cancelled := w.event(5)
	w.register(cancelled, users[0])
	if err := w.booking.CancelEvent(w.ctx, cancelled); err != nil {
		t.Fatal(err)
	}

	both := w.event(5)
	if err := w.booking.CancelEvent(w.ctx, both); err != nil {
		t.Fatal(err)
	}
	w.begin(both)

	for name, test := range map[string]struct {
		event uuid.UUID
		want  error
	}{
		"no such event":         {uuid.New(), booking.ErrEventNotFound},
		"started":               {started, booking.ErrEventStarted},
		"cancelled":             {cancelled, booking.ErrEventCancelled},
		"cancelled and started": {both, booking.ErrEventCancelled},
	} {
		if _, _, err := w.booking.Register(w.ctx, test.event, users[1], booking.ChannelWeb); !errors.Is(err, test.want) {
			t.Errorf("%s: got %v, want %v", name, err, test.want)
		}
	}
	// Someone who is already in gets their registration back, whatever happened since.
	for _, event := range []uuid.UUID{started, cancelled} {
		if _, created, err := w.booking.Register(w.ctx, event, users[0], booking.ChannelWeb); err != nil || created {
			t.Errorf("repeat: created=%v err=%v", created, err)
		}
	}
}

func TestCancelGivesTheSeatToTheFirstInLine(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	event := w.event(1)
	users := w.users(4)
	regs := w.registerAll(event, users)

	w.cancel(event, users[0])

	promoted := w.view(event, users[1]).Registration
	if promoted.Status != booking.StatusConfirmed || promoted.TicketCode == uuid.Nil || promoted.WaitlistPosition != 0 {
		t.Errorf("first in line: %+v", promoted)
	}
	if next := w.view(event, users[2]).Registration; next.WaitlistPosition != 1 {
		t.Errorf("second in line is at %d, want 1", next.WaitlistPosition)
	}
	var kind, key string
	var about uuid.UUID
	w.scan(`SELECT kind, dedupe_key, registration_id FROM notifications`)(&kind, &key, &about)
	if kind != "seat_promoted" || about != regs[1].ID || key != "seat_promoted:"+regs[1].ID.String() {
		t.Errorf("notification: %s %s about %s", kind, key, about)
	}
	if w.view(event, users[0]).Registration != nil {
		t.Error("the cancelled registration is still shown as live")
	}
	w.checkRules(event)

	// Leaving the line promotes nobody.
	w.cancel(event, users[2])
	if e := w.view(event, users[3]); e.WaitlistCount != 1 || e.Registration.WaitlistPosition != 1 {
		t.Errorf("after leaving the line: %d waiting, last one at %d", e.WaitlistCount, e.Registration.WaitlistPosition)
	}
	if n := w.notifications(event, "seat_promoted"); n != 1 {
		t.Errorf("%d promotion messages, want 1", n)
	}
	w.checkRules(event)

	// With nobody left in line the seat becomes free.
	w.cancel(event, users[3])
	w.cancel(event, users[1])
	if e := w.view(event, uuid.Nil); e.ConfirmedCount != 0 || e.WaitlistCount != 0 {
		t.Errorf("empty event: %d confirmed, %d waiting", e.ConfirmedCount, e.WaitlistCount)
	}
	w.checkRules(event)
}

func TestRegisteringAgainGoesToTheBackWithANewTicket(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	event := w.event(1)
	users := w.users(3)
	regs := w.registerAll(event, users)

	// From a seat: the seat is gone to the next in line, and the student is last.
	w.cancel(event, users[0])
	again := w.register(event, users[0])
	if again.ID == regs[0].ID || again.Status != booking.StatusWaitlisted || again.WaitlistPosition != 2 {
		t.Errorf("registered again: %+v", again)
	}

	// Back to a seat: a different ticket than the one that was given up.
	w.cancel(event, users[1])
	w.cancel(event, users[2])
	seated := w.view(event, users[0]).Registration
	if seated.Status != booking.StatusConfirmed || seated.TicketCode == regs[0].TicketCode {
		t.Errorf("seat: %+v, old code %v", seated, regs[0].TicketCode)
	}
	w.checkRules(event)
}

func TestCancelRegistrationRefusals(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	users := w.users(2)

	open := w.event(5)
	reg := w.register(open, users[0])
	if _, err := w.booking.CheckIn(w.ctx, open, booking.Ticket{RegistrationID: reg.ID}, w.organizer); err != nil {
		t.Fatal(err)
	}
	started := w.event(5)
	w.register(started, users[0])
	w.begin(started)
	cancelled := w.event(5)
	w.register(cancelled, users[0])
	if err := w.booking.CancelEvent(w.ctx, cancelled); err != nil {
		t.Fatal(err)
	}

	for name, test := range map[string]struct {
		event, user uuid.UUID
		want        error
	}{
		"no such event":      {uuid.New(), users[0], booking.ErrEventNotFound},
		"never registered":   {open, users[1], booking.ErrNotRegistered},
		"already checked in": {open, users[0], booking.ErrAlreadyCheckedIn},
		"started":            {started, users[0], booking.ErrEventStarted},
		"cancelled":          {cancelled, users[0], booking.ErrEventCancelled},
	} {
		if err := w.booking.CancelRegistration(w.ctx, test.event, test.user); !errors.Is(err, test.want) {
			t.Errorf("%s: got %v, want %v", name, err, test.want)
		}
	}
}

func TestWaitingTooLongIsBusyAndChangesNothing(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	event := w.event(5)
	user := w.users(1)[0]
	release := w.hold(`SELECT 1 FROM events WHERE id = $1 FOR UPDATE`, event)

	ctx, cancel := context.WithTimeout(w.ctx, 200*time.Millisecond)
	defer cancel()
	if _, _, err := w.booking.Register(ctx, event, user, booking.ChannelWeb); !errors.Is(err, booking.ErrBusy) {
		t.Errorf("deadline: got %v, want ErrBusy", err)
	}

	// The same when PostgreSQL gives up first, for either of its two reasons.
	for _, setting := range []string{"lock_timeout", "statement_timeout"} {
		config := w.pool.Config() // a copy
		config.ConnConfig.RuntimeParams[setting] = "100ms"
		pool, err := pgxpool.NewWithConfig(w.ctx, config)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pool.Close)
		if _, _, err := booking.New(pool).Register(w.ctx, event, user, booking.ChannelWeb); !errors.Is(err, booking.ErrBusy) {
			t.Errorf("%s: got %v, want ErrBusy", setting, err)
		}
	}

	release()
	if n := w.number(`SELECT count(*) FROM registrations`); n != 0 {
		t.Errorf("%d registrations were written", n)
	}
}

// ErrBusy promises that nothing was changed. That must also be so when the database
// did the work and only its answer never arrived.
func TestBusyMeansNothingChangedWhenTheAnswerIsLost(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	event := w.event(1)
	users := w.users(2)
	regs := w.registerAll(event, users[:1])
	checkedIn := func() int { return w.number(`SELECT count(*) FROM registrations WHERE checked_in_at IS NOT NULL`) }

	lose := func(name, sql string, call func(context.Context, *booking.Service) error) {
		t.Helper()
		service := w.wiretapped(func(p []byte) bool { return bytes.Contains(p, []byte(sql)) })
		ctx, cancel := context.WithTimeout(w.ctx, time.Second)
		defer cancel()
		if err := call(ctx, service); !errors.Is(err, booking.ErrBusy) {
			t.Errorf("%s: got %v, want ErrBusy", name, err)
		}
	}
	lose("create an event", "INSERT INTO events", func(ctx context.Context, s *booking.Service) error {
		_, err := s.CreateEvent(ctx, booking.NewEvent{
			ClubID: w.club, CreatedBy: w.organizer, Title: "Blitz night", Location: "Room 101",
			StartsAt: time.Now().Add(time.Hour), Capacity: 1,
		})
		return err
	})
	lose("register", "INSERT INTO registrations", func(ctx context.Context, s *booking.Service) error {
		_, _, err := s.Register(ctx, event, users[1], booking.ChannelWeb)
		return err
	})
	lose("cancel a registration", "SET status = 'cancelled'", func(ctx context.Context, s *booking.Service) error {
		return s.CancelRegistration(ctx, event, users[0])
	})
	lose("check in", "SET checked_in_at = now()", func(ctx context.Context, s *booking.Service) error {
		_, err := s.CheckIn(ctx, event, booking.Ticket{Code: regs[0].TicketCode}, w.organizer)
		return err
	})
	if n := checkedIn(); n != 0 {
		t.Errorf("%d checked in after ErrBusy", n)
	}
	w.checkIn(event, booking.Ticket{Code: regs[0].TicketCode})
	lose("undo a check-in", "SET checked_in_at = NULL", func(ctx context.Context, s *booking.Service) error {
		return s.UndoCheckIn(ctx, event, regs[0].ID)
	})
	if n := checkedIn(); n != 1 {
		t.Errorf("%d checked in after ErrBusy, want 1", n)
	}
	if n := w.number(`SELECT count(*) FROM events`); n != 1 {
		t.Errorf("%d events, want 1", n)
	}
	if n := w.number(`SELECT count(*) FROM registrations WHERE status = 'confirmed'`); n != 1 {
		t.Errorf("%d seats given, want 1", n)
	}
	w.checkRules(event)
}

// A deadline that passes while the COMMIT is on its way must not cut it off: nobody
// would know whether the seat was given.
func TestADeadlineDoesNotCutTheCommitOff(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	event := w.event(1)
	ctx, cancel := context.WithCancel(w.ctx)
	defer cancel()
	service := w.wiretapped(func(p []byte) bool {
		if bytes.Contains(p, []byte("commit\x00")) { // not "read committed"
			cancel()
			time.Sleep(100 * time.Millisecond) // time for pgx to act on it, if it listens
		}
		return false
	})
	if _, _, err := service.Register(ctx, event, w.users(1)[0], booking.ChannelWeb); err != nil {
		t.Errorf("got %v", err)
	}
	if n := w.number(`SELECT count(*) FROM registrations`); n != 1 {
		t.Errorf("%d registrations, want 1", n)
	}
}

// An organizer's change that a registration had to wait for decides about it.
func TestRegisterSeesTheChangeItWaitedFor(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		change func(*world, uuid.UUID) error
		want   error
		status booking.RegistrationStatus
	}{
		"the event is called off": {
			change: func(w *world, event uuid.UUID) error { return w.booking.CancelEvent(w.ctx, event) },
			want:   booking.ErrEventCancelled,
		},
		"the limit comes down to the seats taken": {
			change: func(w *world, event uuid.UUID) error {
				return w.booking.UpdateEvent(w.ctx, event, booking.EventChanges{Capacity: new(1)})
			},
			status: booking.StatusWaitlisted,
		},
		"the limit goes up from the seats taken": {
			change: func(w *world, event uuid.UUID) error {
				return w.booking.UpdateEvent(w.ctx, event, booking.EventChanges{Capacity: new(3)})
			},
			status: booking.StatusConfirmed,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			users := w.users(2)
			event := w.event(2)
			w.register(event, users[0])
			if test.want == nil && test.status == booking.StatusConfirmed {
				// Full before the change, so only the change can give a seat.
				if err := w.booking.UpdateEvent(w.ctx, event, booking.EventChanges{Capacity: new(1)}); err != nil {
					t.Fatal(err)
				}
			}
			release := w.hold(`SELECT 1 FROM events WHERE id = $1 FOR UPDATE`, event)

			var changeErr, err error
			var reg booking.Registration
			var wg sync.WaitGroup
			// PostgreSQL serves waiters for a row in the order they arrived.
			wg.Go(func() { changeErr = test.change(w, event) })
			w.waitForBlocked(1)
			wg.Go(func() { reg, _, err = w.booking.Register(w.ctx, event, users[1], booking.ChannelWeb) })
			w.waitForBlocked(2)
			release()
			wg.Wait()

			if changeErr != nil || !errors.Is(err, test.want) || reg.Status != test.status {
				t.Errorf("change: %v; registration: %q, %v", changeErr, reg.Status, err)
			}
			w.checkRules(event)
		})
	}
}

// A reminder refers to the event, so writing one takes a lock on the event's row.
// The lock that guards the seats must not make it wait.
func TestARegistrationDoesNotHoldUpReminders(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	event := w.event(2)
	users := w.users(2)
	reg := w.register(event, users[0])
	release := w.pauseOn(`BEFORE INSERT ON registrations FOR EACH ROW`, `true`)

	var wg sync.WaitGroup
	wg.Go(func() {
		if _, _, err := w.booking.Register(w.ctx, event, users[1], booking.ChannelWeb); err != nil {
			t.Error(err)
		}
	})
	w.waitForBlocked(1) // holding the event's lock

	ctx, cancel := context.WithTimeout(w.ctx, 5*time.Second)
	defer cancel()
	if _, err := w.pool.Exec(ctx, `
		INSERT INTO notifications (kind, user_id, event_id, registration_id, dedupe_key)
		VALUES ('event_reminder', $1, $2, $3, 'reminder')`, users[0], event, reg.ID); err != nil {
		t.Errorf("writing a reminder: %v", err)
	}
	release()
	wg.Wait()
}

// Giving up while waiting in the program looks like giving up on the database, and
// must not use up the turn that was waited for.
func TestGivingUpOnATurnIsBusyAndLosesNothing(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	event := w.event(10)
	users := w.users(2)

	// The first student goes to the event while its lock is held, and so keeps the
	// turn: whoever comes next has to wait for it.
	release := w.hold(`SELECT 1 FROM events WHERE id = $1 FOR UPDATE`, event)
	var wg sync.WaitGroup
	wg.Go(func() {
		if _, _, err := w.booking.Register(w.ctx, event, users[0], booking.ChannelWeb); err != nil {
			t.Error(err)
		}
	})
	w.waitForBlocked(1)

	ctx, cancel := context.WithTimeout(w.ctx, 200*time.Millisecond)
	defer cancel()
	if _, _, err := w.booking.Register(ctx, event, users[1], booking.ChannelWeb); !errors.Is(err, booking.ErrBusy) {
		t.Errorf("got %v, want ErrBusy", err)
	}
	release()
	wg.Wait()
	if n := w.number(`SELECT count(*) FROM registrations WHERE user_id = $1`, users[1]); n != 0 {
		t.Errorf("%d registrations were written for the one who gave up", n)
	}

	// The turn is still there.
	ctx, cancel = context.WithTimeout(w.ctx, 5*time.Second)
	defer cancel()
	if _, _, err := w.booking.Register(ctx, event, users[1], booking.ChannelWeb); err != nil {
		t.Errorf("registering afterwards: %v", err)
	}
}

// The database refuses to hold a wrong state even when the code is bypassed.
func TestTheDatabaseRefusesToBeWrong(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	event := w.event(1)
	users := w.users(3)
	regs := w.registerAll(event, users[:2]) // one seat, one waiting

	for name, test := range map[string]struct {
		constraint string
		sql        []string
		args       []any
	}{
		"a seat that doesn't exist": {
			constraint: "events_never_overbooked",
			sql: []string{
				`INSERT INTO registrations (event_id, user_id, status, channel, confirmed_at)
				 VALUES ($1, $2, 'confirmed', 'web', now())`,
				`UPDATE events SET confirmed_count = confirmed_count + 1
				  WHERE id = $1 AND $2::uuid IS NOT NULL`,
			},
			args: []any{event, users[2]},
		},
		"a free seat while someone waits": {
			constraint: "events_no_idle_seat",
			sql:        []string{`UPDATE events SET capacity = capacity + 1 WHERE id = $1 AND $2::uuid IS NOT NULL`},
			args:       []any{event, users[2]},
		},
		"a second live registration": {
			constraint: "registrations_one_live_per_student",
			sql: []string{`INSERT INTO registrations (event_id, user_id, status, channel)
				VALUES ($1, $2, 'waitlisted', 'web')`},
			args: []any{event, users[0]},
		},
		"a checked-in place in line": {
			constraint: "registrations_check2",
			sql:        []string{`UPDATE registrations SET checked_in_at = now() WHERE event_id = $1 AND id = $2`},
			args:       []any{event, regs[1].ID},
		},
	} {
		tx, err := w.pool.Begin(w.ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, sql := range test.sql {
			if _, err = tx.Exec(w.ctx, sql, test.args...); err != nil {
				break
			}
		}
		if got := constraintName(err); got != test.constraint {
			t.Errorf("%s: refused by %q (%v), want %q", name, got, err, test.constraint)
		}
		_ = tx.Rollback(w.ctx)
	}
	w.checkRules(event)
}

// statements remembers what was sent to the database.
type statements struct{ sent []string }

func (s *statements) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	s.sent = append(s.sent, data.SQL)
	return ctx
}

func (s *statements) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// Half of the presses in a rush change nothing. Their COMMIT would wait for the
// disk while holding the event's lock, so they roll back.
func TestARepeatPressDoesNotCommit(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	event := w.event(1)
	user := w.users(1)[0]
	log := &statements{}
	config := w.pool.Config() // a copy
	config.ConnConfig.Tracer = log
	pool, err := pgxpool.NewWithConfig(w.ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	service := booking.New(pool)

	for press, want := range []string{"commit", "rollback"} {
		log.sent = nil
		if _, _, err := service.Register(w.ctx, event, user, booking.ChannelWeb); err != nil {
			t.Fatal(err)
		}
		if got := log.sent[len(log.sent)-1]; got != want {
			t.Errorf("press %d ended with %q, want %q", press+1, got, want)
		}
	}
}
