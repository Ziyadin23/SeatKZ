package booking_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/Ziyadin23/SeatKZ/internal/booking"
)

func eventIDs(events []booking.Event) []uuid.UUID {
	ids := make([]uuid.UUID, len(events))
	for i, e := range events {
		ids[i] = e.ID
	}
	return ids
}

// The API's tests cover these lists through HTTP; this is what the bot relies on.
func TestListsOfEvents(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first, second, third := w.event(1), w.event(1), w.event(1)
	w.exec(`UPDATE events SET starts_at = (SELECT starts_at FROM events WHERE id = $1) + interval '1 second'
		WHERE id = $2`, first, second)
	w.exec(`UPDATE events SET starts_at = (SELECT starts_at FROM events WHERE id = $1) + interval '2 seconds'
		WHERE id = $2`, first, third)
	users := w.users(2)
	w.register(second, users[0])
	w.register(third, users[1])
	w.register(third, users[0])

	var after booking.Position
	var seen []uuid.UUID
	for {
		events, next, err := w.booking.UpcomingEvents(w.ctx, users[0], after, 2)
		if err != nil {
			t.Fatal(err)
		}
		seen = append(seen, eventIDs(events)...)
		if next == nil {
			break
		}
		after = *next
	}
	if !slices.Equal(seen, []uuid.UUID{first, second, third}) {
		t.Errorf("upcoming: %v", seen)
	}

	mine, err := w.booking.MyEvents(w.ctx, users[0])
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(eventIDs(mine), []uuid.UUID{second, third}) {
		t.Fatalf("mine: %v", eventIDs(mine))
	}
	if r := mine[0].Registration; r == nil || r.TicketCode == uuid.Nil || r.EventID != second {
		t.Errorf("seated: %+v", r)
	}
	if r := mine[1].Registration; r == nil || r.WaitlistPosition != 1 || r.TicketCode != uuid.Nil {
		t.Errorf("waiting: %+v", r)
	}

	club, err := w.booking.ClubEvents(w.ctx, w.club, w.organizer)
	if err != nil || !slices.Equal(eventIDs(club), []uuid.UUID{third, second, first}) || !club[0].CanManage {
		t.Errorf("club: %v %v", eventIDs(club), err)
	}

	attendees, err := w.booking.Attendees(w.ctx, third)
	if err != nil || len(attendees) != 2 || attendees[0].Status != booking.StatusConfirmed ||
		attendees[0].WaitlistPosition != 0 || attendees[1].WaitlistPosition != 1 {
		t.Errorf("attendees: %+v %v", attendees, err)
	}
}

func TestUpdateEventSaysHowManySeatsAreTaken(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	event := w.event(5)
	w.registerAll(event, w.users(3))

	err := w.booking.UpdateEvent(w.ctx, event, booking.EventChanges{Capacity: new(2)})
	var full *booking.CapacityError
	if !errors.As(err, &full) || full.Confirmed != 3 || !errors.Is(err, booking.ErrCapacityBelowConfirmed) {
		t.Errorf("got %v", err)
	}

	// A mistake in the request is named before the event's state.
	w.begin(event)
	var invalid *booking.ValidationError
	err = w.booking.UpdateEvent(w.ctx, event, booking.EventChanges{Location: new("a\x00b")})
	if !errors.As(err, &invalid) || invalid.Fields["location"] == "" {
		t.Errorf("got %v", err)
	}
}

// Seated people are listed by name and the others in the order of the line, which
// is that of queue_number wherever the rows happen to lie.
func TestTheLineIsServedByQueueNumber(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	event := w.event(3)
	// In the order they register: three get a seat, three wait, the last one leaves.
	names := []string{"Zhanna", "asel", "Daniyar", "Timur", "Aida", "Marat"}
	users := w.users(len(names))
	for i, name := range names {
		w.exec(`UPDATE users SET name = $2 WHERE id = $1`, users[i], name)
	}
	regs := w.registerAll(event, users)
	w.cancel(event, users[5])
	// Writing the first in line again puts the row behind the others.
	w.exec(`UPDATE registrations SET channel = 'telegram' WHERE id = $1`, regs[3].ID)
	service := w.frontToBack()

	attendees, err := service.Attendees(w.ctx, event)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, a := range attendees {
		got = append(got, fmt.Sprintf("%s %d", a.Name, a.WaitlistPosition))
	}
	if want := []string{"asel 0", "Daniyar 0", "Zhanna 0", "Timur 1", "Aida 2"}; !slices.Equal(got, want) {
		t.Errorf("attendees: %q, want %q", got, want)
	}

	if err := service.CancelRegistration(w.ctx, event, users[0]); err != nil {
		t.Fatal(err)
	}
	if r := w.view(event, users[3]).Registration; r.Status != booking.StatusConfirmed {
		t.Errorf("the first in line didn't get the seat: %+v", r)
	}
	w.checkRules(event)
}

func TestWhichEventsTheListsShow(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	user := w.users(1)[0]
	// startingIn publishes an event of the club that the user has registered for.
	startingIn := func(d string) uuid.UUID {
		event := w.event(5)
		w.register(event, user)
		w.exec(`UPDATE events SET starts_at = now() + $2::interval WHERE id = $1`, event, d)
		return event
	}
	later, calledOff, soon := startingIn("2 hours"), startingIn("30 minutes"), startingIn("1 hour")
	older, past := startingIn("-2 hours"), startingIn("-1 hour")
	if err := w.booking.CancelEvent(w.ctx, calledOff); err != nil {
		t.Fatal(err)
	}
	var elsewhere uuid.UUID // another club's event
	w.scan(`WITH club AS (INSERT INTO clubs (name, created_by) VALUES ('Go Club', $1) RETURNING id)
		INSERT INTO events (club_id, title, location, starts_at, capacity, created_by)
		SELECT id, 'Go night', 'Room 2', now() + interval '3 hours', 5, $1 FROM club
		RETURNING id`, w.organizer)(&elsewhere)

	upcoming, _, err := w.booking.UpcomingEvents(w.ctx, user, booking.Position{}, 10)
	if want := []uuid.UUID{soon, later, elsewhere}; err != nil || !slices.Equal(eventIDs(upcoming), want) {
		t.Errorf("upcoming: %v %v, want %v", eventIDs(upcoming), err, want)
	}
	// Still to come first, the soonest at the top; then past, the latest at the top.
	mine, err := w.booking.MyEvents(w.ctx, user)
	if want := []uuid.UUID{calledOff, soon, later, past, older}; err != nil || !slices.Equal(eventIDs(mine), want) {
		t.Errorf("mine: %v %v, want %v", eventIDs(mine), err, want)
	}
	club, err := w.booking.ClubEvents(w.ctx, w.club, w.organizer)
	if want := []uuid.UUID{later, soon, calledOff, past, older}; err != nil || !slices.Equal(eventIDs(club), want) {
		t.Errorf("club: %v %v, want %v", eventIDs(club), err, want)
	}
}

// Pages follow each other also through events that start at the same moment.
func TestPagesOfEventsThatStartTogether(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for range 4 {
		w.event(1)
	}
	w.exec(`UPDATE events SET starts_at = now() + interval '1 hour'`)
	// Writing them again, the highest id first, leaves them lying in that order.
	events := w.ids(`SELECT id FROM events ORDER BY id DESC`)
	for _, event := range events {
		w.exec(`UPDATE events SET capacity = 2 WHERE id = $1`, event)
	}
	slices.Reverse(events)

	service := w.frontToBack()
	var after booking.Position
	var seen []uuid.UUID
	for range len(events) + 1 {
		page, next, err := service.UpcomingEvents(w.ctx, uuid.Nil, after, 1)
		if err != nil {
			t.Fatal(err)
		}
		seen = append(seen, eventIDs(page)...)
		if next == nil {
			break
		}
		after = *next
	}
	if !slices.Equal(seen, events) {
		t.Errorf("paged through %v, want %v", seen, events)
	}
}

// The lists that aren't paged stop somewhere.
func TestTheUnpagedListsHaveALimit(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	user := w.users(1)[0]
	w.exec(`INSERT INTO events (club_id, title, location, starts_at, capacity, created_by)
		SELECT $1, 'Blitz night', 'Room 101', now() + i * interval '1 hour', 1, $2
		  FROM generate_series(1, 201) i`, w.club, w.organizer)
	w.exec(`INSERT INTO registrations (event_id, user_id, status, channel)
		SELECT id, $1, 'waitlisted', 'web' FROM events`, user)

	club, err := w.booking.ClubEvents(w.ctx, w.club, w.organizer)
	if err != nil || len(club) != 200 {
		t.Errorf("club: %d events, %v", len(club), err)
	}
	mine, err := w.booking.MyEvents(w.ctx, user)
	if err != nil || len(mine) != 100 {
		t.Errorf("mine: %d events, %v", len(mine), err)
	}
}
