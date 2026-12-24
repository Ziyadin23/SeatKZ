package booking_test

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Ziyadin23/SeatKZ/internal/booking"
)

type answer struct {
	reg     booking.Registration
	created bool
	err     error
}

// reportErrors says how many calls failed with each message, without stopping the
// test: what ended up in the rows is worth seeing as well.
func reportErrors(t testing.TB, errs []error) {
	t.Helper()
	byMessage := map[string]int{}
	for _, err := range errs {
		if err != nil {
			byMessage[err.Error()]++
		}
	}
	for message, n := range byMessage {
		t.Errorf("%d calls failed: %s", n, message)
	}
}

// 500 students, 100 seats, everyone pressing Register twice at the same moment.
func TestRush(t *testing.T) {
	t.Parallel()
	const students, seats = 500, 100
	w := newWorld(t)
	event := w.event(seats)
	users := w.users(students)
	services := w.processes()

	answers := make([]answer, 2*students) // answers[2i] and [2i+1] are one student's
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range answers {
		wg.Go(func() {
			<-start
			a := &answers[i]
			a.reg, a.created, a.err = services[i%len(services)].Register(w.ctx, event, users[i/2], booking.ChannelWeb)
		})
	}
	began := time.Now()
	close(start)
	wg.Wait()
	t.Logf("%d calls in %v", len(answers), time.Since(began).Round(time.Millisecond))

	errs := make([]error, len(answers))
	created := 0
	var positions []int // as told to the students who were put in line
	for i, a := range answers {
		errs[i] = a.err
		if a.created {
			created++
			if a.reg.Status == booking.StatusWaitlisted {
				positions = append(positions, a.reg.WaitlistPosition)
			}
		}
	}
	reportErrors(t, errs)

	// Everything from here is read from the rows, not from the counters.
	var confirmed, waiting, rows, people int
	w.scan(`
		SELECT count(*) FILTER (WHERE status = 'confirmed'),
		       count(*) FILTER (WHERE status = 'waitlisted'),
		       count(*), count(DISTINCT user_id)
		  FROM registrations WHERE event_id = $1`, event)(&confirmed, &waiting, &rows, &people)
	if confirmed != seats || waiting != students-seats || rows != students || people != students {
		t.Errorf("%d confirmed, %d waiting, %d rows for %d people; want %d, %d, %d for %d",
			confirmed, waiting, rows, people, seats, students-seats, students, students)
	}
	if created != students {
		t.Errorf("%d calls reported a new registration, want %d", created, students)
	}
	slices.Sort(positions)
	if len(positions) != students-seats {
		t.Errorf("%d students were given a place in line, want %d", len(positions), students-seats)
	}
	for i, position := range positions {
		if position != i+1 {
			t.Errorf("places in line are not 1 to %d: got %d where %d belongs", students-seats, position, i+1)
			break
		}
	}
	for i := 0; i < len(answers); i += 2 {
		if a, b := answers[i], answers[i+1]; a.reg.ID != b.reg.ID || a.reg.WaitlistPosition != b.reg.WaitlistPosition {
			t.Errorf("student %d got two different answers: %+v and %+v", i/2, a.reg, b.reg)
			break
		}
	}
	w.checkRules(event) // also: every seat went to someone ahead of the whole line
}

// A full event with a waitlist: 30 people with seats cancel while 50 newcomers
// register, all at once.
func TestCancellationsDuringARush(t *testing.T) {
	t.Parallel()
	const seats, inLine, leaving, newcomers = 50, 60, 30, 50
	w := newWorld(t)
	event := w.event(seats)
	early := w.users(seats + inLine)
	regs := w.registerAll(event, early)
	late := w.users(newcomers)

	// Records the order in which people in line got their seats.
	w.exec(`CREATE TABLE promotions (n bigserial, registration_id uuid)`)
	w.exec(`CREATE FUNCTION record_promotion() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN INSERT INTO promotions (registration_id) VALUES (NEW.id); RETURN NEW; END $$`)
	w.exec(`CREATE TRIGGER promotion AFTER UPDATE ON registrations FOR EACH ROW
		WHEN (OLD.status = 'waitlisted' AND NEW.status = 'confirmed')
		EXECUTE FUNCTION record_promotion()`)

	services := w.processes()
	errs := make([]error, leaving+newcomers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range leaving {
		wg.Go(func() {
			<-start
			errs[i] = services[i%len(services)].CancelRegistration(w.ctx, event, early[i])
		})
	}
	for i := range newcomers {
		wg.Go(func() {
			<-start
			_, _, errs[leaving+i] = services[i%len(services)].Register(w.ctx, event, late[i], booking.ChannelWeb)
		})
	}
	close(start)
	wg.Wait()
	reportErrors(t, errs)

	firstInLine := make([]uuid.UUID, leaving)
	for i := range firstInLine {
		firstInLine[i] = regs[seats+i].ID
	}
	promoted := w.ids(`SELECT registration_id FROM promotions ORDER BY n`)
	if !slices.Equal(promoted, firstInLine) {
		t.Errorf("promoted, in this order:\n%v\nwant the first %d in line:\n%v", promoted, leaving, firstInLine)
	}
	told := w.ids(`
		SELECT n.registration_id FROM notifications n
		  JOIN promotions p ON p.registration_id = n.registration_id
		 WHERE n.kind = 'seat_promoted' ORDER BY p.n`)
	if !slices.Equal(told, firstInLine) || w.notifications(event, "seat_promoted") != leaving {
		t.Errorf("not exactly one message for each of the %d promoted: %d messages", leaving,
			w.notifications(event, "seat_promoted"))
	}
	for i, user := range late {
		if r := w.view(event, user).Registration; r == nil || r.Status != booking.StatusWaitlisted ||
			r.WaitlistPosition <= inLine-leaving {
			t.Errorf("newcomer %d got ahead of the line: %+v", i, r)
		}
	}
	for i, user := range early[seats+leaving:] {
		if r := w.view(event, user).Registration; r.WaitlistPosition != i+1 {
			t.Errorf("student still waiting is at %d, want %d", r.WaitlistPosition, i+1)
		}
	}
	if e := w.view(event, uuid.Nil); e.ConfirmedCount != seats || e.WaitlistCount != inLine-leaving+newcomers {
		t.Errorf("%d confirmed and %d waiting", e.ConfirmedCount, e.WaitlistCount)
	}
	w.checkRules(event)
}

// While one event is rushed, its queue must wait in the program. If it waited for
// the event's lock in the database, it would hold every connection there is.
func TestARushLeavesConnectionsForEveryoneElse(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	rushed := w.event(10)
	// Another first byte, or the two events would share their turns.
	other := w.event(5)
	for other[0] == rushed[0] {
		other = w.event(5)
	}
	users := w.users(5 * int(w.pool.Config().MaxConns))
	visitor := w.users(1)[0]
	release := w.hold(`SELECT 1 FROM events WHERE id = $1 FOR UPDATE`, rushed)

	errs := make([]error, len(users))
	var wg sync.WaitGroup
	for i, user := range users {
		wg.Go(func() {
			_, _, errs[i] = w.booking.Register(w.ctx, rushed, user, booking.ChannelWeb)
		})
	}
	// Time for all of them to get as far as they can. Nobody can finish.
	time.Sleep(500 * time.Millisecond)
	// One at a time, so that nobody is passed by someone who came later.
	if n := w.number(`SELECT count(*) FROM pg_stat_activity
		 WHERE datname = current_database() AND wait_event_type = 'Lock'`); n != 1 {
		t.Errorf("%d registrations for one event are at the database, want 1", n)
	}

	ctx, cancel := context.WithTimeout(w.ctx, 5*time.Second)
	defer cancel()
	if _, err := w.booking.Event(ctx, other, visitor); err != nil {
		t.Errorf("reading another event: %v", err)
	}
	if _, _, err := w.booking.Register(ctx, other, visitor, booking.ChannelWeb); err != nil {
		t.Errorf("registering for another event: %v", err)
	}

	release()
	wg.Wait()
	reportErrors(t, errs)
	if n := w.number(`SELECT count(*) FROM registrations WHERE event_id = $1`, rushed); n != len(users) {
		t.Errorf("%d of the %d who waited are registered", n, len(users))
	}
	w.checkRules(rushed)
}
