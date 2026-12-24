package booking_test

import (
	"errors"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/Ziyadin23/SeatKZ/internal/booking"
)

func (w *world) checkIn(event uuid.UUID, ticket booking.Ticket) booking.CheckInResult {
	w.t.Helper()
	result, err := w.booking.CheckIn(w.ctx, event, ticket, w.organizer)
	if err != nil {
		w.t.Fatalf("check in: %v", err)
	}
	return result
}

func TestCheckInAndUndo(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	event := w.event(2)
	users := w.users(2)
	regs := w.registerAll(event, users)

	for _, ticket := range []booking.Ticket{{Code: regs[0].TicketCode}, {RegistrationID: regs[1].ID}} {
		first := w.checkIn(event, ticket)
		if first.AlreadyCheckedIn || first.Attendee.CheckedInAt == nil || first.Attendee.Name == "" ||
			first.Attendee.Status != booking.StatusConfirmed {
			t.Errorf("first scan: %+v", first)
		}
		second := w.checkIn(event, ticket)
		if !second.AlreadyCheckedIn || second.Attendee.RegistrationID != first.Attendee.RegistrationID ||
			!second.Attendee.CheckedInAt.Equal(*first.Attendee.CheckedInAt) {
			t.Errorf("second scan: %+v", second)
		}
	}
	if n := w.number(`SELECT count(*) FROM registrations WHERE checked_in_by = $1`, w.organizer); n != 2 {
		t.Errorf("%d check-ins record who did them", n)
	}
	if w.view(event, users[0]).Registration.CheckedInAt == nil {
		t.Error("the student's registration doesn't show the check-in")
	}

	for range 2 { // undoing what isn't checked in also succeeds
		if err := w.booking.UndoCheckIn(w.ctx, event, regs[0].ID); err != nil {
			t.Fatal(err)
		}
	}
	if n := w.number(`SELECT count(*) FROM registrations WHERE checked_in_at IS NOT NULL OR checked_in_by IS NOT NULL`); n != 1 {
		t.Errorf("%d check-ins left after undoing one of two", n)
	}
	if again := w.checkIn(event, booking.Ticket{Code: regs[0].TicketCode}); again.AlreadyCheckedIn {
		t.Error("after undo the next scan should count")
	}
}

func TestCheckInRefusals(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	event := w.event(1)
	users := w.users(3)
	regs := w.registerAll(event, users) // one seated, two waiting
	w.cancel(event, users[2])

	other := w.event(1)
	elsewhere := w.register(other, users[0])

	cancelled := w.event(1)
	calledOff := w.register(cancelled, users[0])
	if err := w.booking.CancelEvent(w.ctx, cancelled); err != nil {
		t.Fatal(err)
	}

	for name, test := range map[string]struct {
		event  uuid.UUID
		ticket booking.Ticket
		want   error
	}{
		"no such event":                  {uuid.New(), booking.Ticket{Code: regs[0].TicketCode}, booking.ErrEventNotFound},
		"event cancelled":                {cancelled, booking.Ticket{Code: calledOff.TicketCode}, booking.ErrEventCancelled},
		"unknown code":                   {event, booking.Ticket{Code: uuid.New()}, booking.ErrTicketNotFound},
		"unknown registration":           {event, booking.Ticket{RegistrationID: uuid.New()}, booking.ErrTicketNotFound},
		"empty ticket":                   {event, booking.Ticket{}, booking.ErrTicketNotFound},
		"code of another event":          {event, booking.Ticket{Code: elsewhere.TicketCode}, booking.ErrTicketForAnotherEvent},
		"registration of another event":  {event, booking.Ticket{RegistrationID: elsewhere.ID}, booking.ErrTicketForAnotherEvent},
		"on the waitlist":                {event, booking.Ticket{RegistrationID: regs[1].ID}, booking.ErrOnWaitlist},
		"cancelled registration":         {event, booking.Ticket{RegistrationID: regs[2].ID}, booking.ErrRegistrationCancelled},
		"a code isn't a registration id": {event, booking.Ticket{RegistrationID: regs[0].TicketCode}, booking.ErrTicketNotFound},
	} {
		if _, err := w.booking.CheckIn(w.ctx, test.event, test.ticket, w.organizer); !errors.Is(err, test.want) {
			t.Errorf("%s: got %v, want %v", name, err, test.want)
		}
	}

	for name, test := range map[string]struct {
		event, registration uuid.UUID
		want                error
	}{
		"no such event":        {uuid.New(), regs[0].ID, booking.ErrEventNotFound},
		"unknown registration": {event, uuid.New(), booking.ErrTicketNotFound},
		"another event's":      {event, elsewhere.ID, booking.ErrTicketNotFound},
	} {
		if err := w.booking.UndoCheckIn(w.ctx, test.event, test.registration); !errors.Is(err, test.want) {
			t.Errorf("undo, %s: got %v, want %v", name, err, test.want)
		}
	}
}

// Two door staff scan one ticket. The test holds the row until both scans are
// waiting for it, so they really do collide.
func TestTwoScansAtTheSameMomentLetOnePersonInOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	event := w.event(1)
	reg := w.register(event, w.users(1)[0])
	release := w.hold(`SELECT 1 FROM registrations WHERE id = $1 FOR UPDATE`, reg.ID)

	results := make([]booking.CheckInResult, 2)
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range results {
		wg.Go(func() {
			results[i], errs[i] = w.booking.CheckIn(w.ctx, event, booking.Ticket{Code: reg.TicketCode}, w.organizer)
		})
	}
	w.waitForBlocked(2)
	release()
	wg.Wait()

	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
	if results[0].AlreadyCheckedIn == results[1].AlreadyCheckedIn {
		t.Errorf("both scans answered already_checked_in=%v", results[0].AlreadyCheckedIn)
	}
}

// A check-in and a cancellation of one ticket can't both succeed, whichever gets
// to the row first.
func TestCheckInAgainstCancellation(t *testing.T) {
	t.Parallel()
	for _, first := range []string{"check-in", "cancellation"} {
		t.Run(first+" first", func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			event := w.event(1)
			users := w.users(2)
			regs := w.registerAll(event, users)
			release := w.hold(`SELECT 1 FROM registrations WHERE id = $1 FOR UPDATE`, regs[0].ID)

			var checkInErr, cancelErr error
			var wg sync.WaitGroup
			steps := []func(){
				func() {
					_, checkInErr = w.booking.CheckIn(w.ctx, event, booking.Ticket{Code: regs[0].TicketCode}, w.organizer)
				},
				func() { cancelErr = w.booking.CancelRegistration(w.ctx, event, users[0]) },
			}
			if first == "cancellation" {
				steps[0], steps[1] = steps[1], steps[0]
			}
			// PostgreSQL serves waiters for a row in the order they arrived.
			for i, step := range steps {
				wg.Go(step)
				w.waitForBlocked(i + 1)
			}
			release()
			wg.Wait()

			if first == "check-in" {
				if checkInErr != nil || !errors.Is(cancelErr, booking.ErrAlreadyCheckedIn) {
					t.Errorf("check-in: %v, cancellation: %v", checkInErr, cancelErr)
				}
			} else if cancelErr != nil || !errors.Is(checkInErr, booking.ErrRegistrationCancelled) {
				t.Errorf("cancellation: %v, check-in: %v", cancelErr, checkInErr)
			}
			w.checkRules(event)
		})
	}
}

// A scan first tries to check the ticket in and, if nothing changed, looks why. A
// ticket that changes in between, here because its owner is moved up from the
// waitlist at that moment, must be tried again.
func TestAScanJustAsSomeoneIsMovedUp(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	event := w.event(1)
	users := w.users(2)
	regs := w.registerAll(event, users)
	// Stops the scan after it has found nothing to change.
	release := w.pauseOn(`AFTER UPDATE ON registrations FOR EACH STATEMENT`,
		`current_query() LIKE '%checked_in_at = now()%'`)

	var result booking.CheckInResult
	var err error
	var wg sync.WaitGroup
	wg.Go(func() {
		result, err = w.booking.CheckIn(w.ctx, event, booking.Ticket{RegistrationID: regs[1].ID}, w.organizer)
	})
	w.waitForBlocked(1)
	w.cancel(event, users[0])
	release()
	wg.Wait()

	if err != nil || result.AlreadyCheckedIn || result.Attendee.CheckedInAt == nil {
		t.Errorf("got %+v, %v; want them let in", result, err)
	}
}

// Many tickets, each scanned twice and cancelled at once, in no set order.
func TestBusyDoor(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	const seats = 60
	event := w.event(seats)
	users := w.users(seats + 20)
	regs := w.registerAll(event, users)

	type outcome struct {
		scans     [2]booking.CheckInResult
		scanErrs  [2]error
		cancelErr error
	}
	outcomes := make([]outcome, seats)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range outcomes {
		o := &outcomes[i]
		for scan := range o.scans {
			wg.Go(func() {
				<-start
				o.scans[scan], o.scanErrs[scan] = w.booking.CheckIn(w.ctx, event,
					booking.Ticket{Code: regs[i].TicketCode}, w.organizer)
			})
		}
		if i%3 == 0 {
			wg.Go(func() {
				<-start
				o.cancelErr = w.booking.CancelRegistration(w.ctx, event, users[i])
			})
		}
	}
	close(start)
	wg.Wait()

	for i, o := range outcomes {
		if i%3 == 0 && o.cancelErr == nil {
			// The cancellation won, so neither scan may have let them in.
			for _, err := range o.scanErrs {
				if !errors.Is(err, booking.ErrRegistrationCancelled) {
					t.Errorf("ticket %d was cancelled, yet a scan answered %v", i, err)
				}
			}
			continue
		}
		if i%3 == 0 && !errors.Is(o.cancelErr, booking.ErrAlreadyCheckedIn) {
			t.Errorf("ticket %d: cancellation failed with %v", i, o.cancelErr)
		}
		if err := errors.Join(o.scanErrs[0], o.scanErrs[1]); err != nil {
			t.Errorf("ticket %d: %v", i, err)
		} else if o.scans[0].AlreadyCheckedIn == o.scans[1].AlreadyCheckedIn {
			t.Errorf("ticket %d: both scans answered already_checked_in=%v", i, o.scans[0].AlreadyCheckedIn)
		}
	}
	w.checkRules(event)
}
