package booking_test

import (
	"errors"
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
