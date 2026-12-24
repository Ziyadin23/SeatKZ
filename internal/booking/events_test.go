package booking_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Ziyadin23/SeatKZ/internal/booking"
)

func TestCreateEventSaysWhatIsWrong(t *testing.T) {
	t.Parallel()
	w := newWorld(t)

	_, err := w.booking.CreateEvent(w.ctx, booking.NewEvent{
		ClubID: w.club, CreatedBy: w.organizer,
		Title: "  ab  ", Description: strings.Repeat("я", 4001), Location: "a\x00b",
		StartsAt: time.Now().Add(-time.Second), Capacity: 10001,
	})
	var invalid *booking.ValidationError
	if !errors.As(err, &invalid) {
		t.Fatalf("got %v", err)
	}
	for _, field := range []string{"title", "description", "location", "startsAt", "capacity"} {
		if invalid.Fields[field] == "" {
			t.Errorf("nothing said about %s: %v", field, invalid.Fields)
		}
	}
	if n := w.number(`SELECT count(*) FROM events`); n != 0 {
		t.Errorf("%d events were created", n)
	}

	// The limits count characters, not bytes, and surrounding space doesn't count.
	id, err := w.booking.CreateEvent(w.ctx, booking.NewEvent{
		ClubID: w.club, CreatedBy: w.organizer,
		Title: "  " + strings.Repeat("ә", 120) + " ", Description: " " + strings.Repeat("я", 4000) + "\n", Location: " ВП ",
		StartsAt: time.Now().Add(time.Hour), Capacity: 10000,
	})
	if err != nil {
		t.Fatal(err)
	}
	e := w.view(id, uuid.Nil)
	if e.Title != strings.Repeat("ә", 120) || e.Description != strings.Repeat("я", 4000) || e.Location != "ВП" {
		t.Errorf("stored with the space around it: %q, %q", e.Title, e.Location)
	}

	// A title pasted from a spreadsheet has tabs and line breaks in it, which nobody can
	// see to remove. A description keeps its own.
	id, err = w.booking.CreateEvent(w.ctx, booking.NewEvent{
		ClubID: w.club, CreatedBy: w.organizer,
		Title: "\tRobot\tfight \r\n night", Description: "a  b\n\tc", Location: "Lab\u00a0\u00a07\u2028",
		StartsAt: time.Now().Add(time.Hour), Capacity: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	e = w.view(id, uuid.Nil)
	if e.Title != "Robot fight night" || e.Description != "a  b\n\tc" || e.Location != "Lab 7" {
		t.Errorf("%q, %q, %q", e.Title, e.Description, e.Location)
	}
}

// One step past every limit is named as a mistake, not left for the database to
// refuse.
func TestEveryLimitOfAnEventsFields(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	event := w.event(5)
	for _, test := range []struct {
		field  string
		change booking.EventChanges
	}{
		{"title", booking.EventChanges{Title: new("ab")}},
		{"title", booking.EventChanges{Title: new(strings.Repeat("a", 121))}},
		{"description", booking.EventChanges{Description: new(strings.Repeat("a", 4001))}},
		{"description", booking.EventChanges{Description: new("not UTF-8: \xff")}},
		{"location", booking.EventChanges{Location: new("a")}},
		{"location", booking.EventChanges{Location: new(strings.Repeat("a", 201))}},
		{"capacity", booking.EventChanges{Capacity: new(0)}},
		{"capacity", booking.EventChanges{Capacity: new(10001)}},
	} {
		err := w.booking.UpdateEvent(w.ctx, event, test.change)
		var invalid *booking.ValidationError
		if !errors.As(err, &invalid) || invalid.Fields[test.field] == "" {
			t.Errorf("%s: got %v", test.field, err)
		}
	}
}

func TestEventAsTheViewerSeesIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	event := w.event(1)
	users := w.users(3)
	w.registerAll(event, users[:2])

	visitor := w.view(event, uuid.Nil)
	if visitor.ClubID != w.club || visitor.ClubName != "Chess Club" || visitor.Title != "Blitz night" ||
		visitor.Status != booking.EventUpcoming || visitor.Capacity != 1 ||
		visitor.ConfirmedCount != 1 || visitor.WaitlistCount != 1 ||
		visitor.Registration != nil || visitor.CanManage {
		t.Errorf("visitor sees %+v", visitor)
	}
	if e := w.view(event, w.organizer); !e.CanManage || e.Registration != nil {
		t.Errorf("organizer sees canManage=%v registration=%v", e.CanManage, e.Registration)
	}
	stranger := w.users(1)[0]
	w.exec(`WITH club AS (INSERT INTO clubs (name, created_by) VALUES ('Go Club', $1) RETURNING id)
		INSERT INTO club_organizers (club_id, user_id) SELECT id, $1 FROM club`, stranger)
	if w.view(event, stranger).CanManage {
		t.Error("the organizer of another club can manage this event")
	}
	if r := w.view(event, users[1]).Registration; r == nil || r.WaitlistPosition != 1 || r.TicketCode != uuid.Nil {
		t.Errorf("waiting student sees %+v", r)
	}
	if r := w.view(event, users[0]).Registration; r == nil || r.TicketCode == uuid.Nil || r.RegisteredAt.IsZero() {
		t.Errorf("seated student sees %+v", r)
	}
	if r := w.view(event, users[2]).Registration; r != nil {
		t.Errorf("unregistered student sees %+v", r)
	}

	w.begin(event)
	if e := w.view(event, uuid.Nil); e.Status != booking.EventStarted {
		t.Errorf("status %s, want started", e.Status)
	}
	w.exec(`UPDATE events SET cancelled_at = now() WHERE id = $1`, event)
	if e := w.view(event, uuid.Nil); e.Status != booking.EventCancelled {
		t.Errorf("status %s, want cancelled even though it has also started", e.Status)
	}
	if _, err := w.booking.Event(w.ctx, uuid.New(), uuid.Nil); !errors.Is(err, booking.ErrEventNotFound) {
		t.Errorf("unknown event: %v", err)
	}
}

func TestRaisingTheCapacityPromotesInOrder(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	event := w.event(2)
	users := w.users(7)
	w.registerAll(event, users)

	if err := w.booking.UpdateEvent(w.ctx, event, booking.EventChanges{Capacity: new(5)}); err != nil {
		t.Fatal(err)
	}
	for i, user := range users {
		r := w.view(event, user).Registration
		switch {
		case i < 5 && r.Status != booking.StatusConfirmed:
			t.Errorf("student %d should have a seat: %+v", i, r)
		case i >= 5 && r.WaitlistPosition != i-4:
			t.Errorf("student %d is at %d in line, want %d", i, r.WaitlistPosition, i-4)
		}
	}
	got := w.ids(`SELECT user_id FROM notifications WHERE kind = 'seat_promoted'`)
	if len(got) != 3 || !slices.Contains(got, users[2]) || !slices.Contains(got, users[3]) || !slices.Contains(got, users[4]) {
		t.Errorf("promotion messages to %v", got)
	}
	// Only the capacity changed, so there is nothing to announce.
	if n := w.notifications(event, "event_changed"); n != 0 {
		t.Errorf("%d change announcements", n)
	}
	w.checkRules(event)

	// More seats than people waiting leaves seats free.
	if err := w.booking.UpdateEvent(w.ctx, event, booking.EventChanges{Capacity: new(100)}); err != nil {
		t.Fatal(err)
	}
	if e := w.view(event, uuid.Nil); e.ConfirmedCount != 7 || e.WaitlistCount != 0 || e.Capacity != 100 {
		t.Errorf("%d confirmed, %d waiting, capacity %d", e.ConfirmedCount, e.WaitlistCount, e.Capacity)
	}
	w.checkRules(event)

	// The limit can go down as far as the seats that are taken, and no further.
	err := w.booking.UpdateEvent(w.ctx, event, booking.EventChanges{Capacity: new(6), Title: new("Rapid night")})
	if !errors.Is(err, booking.ErrCapacityBelowConfirmed) {
		t.Errorf("capacity 6 with 7 seated: %v", err)
	}
	if e := w.view(event, uuid.Nil); e.Capacity != 100 || e.Title != "Blitz night" {
		t.Errorf("a refused update changed the event: %+v", e)
	}
	if err := w.booking.UpdateEvent(w.ctx, event, booking.EventChanges{Capacity: new(7)}); err != nil {
		t.Fatal(err)
	}
	w.checkRules(event)
}

func TestANewTimeOrPlaceIsAnnounced(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	event := w.event(2)
	users := w.users(5)
	w.registerAll(event, users)
	w.cancel(event, users[4]) // a cancelled registration hears nothing
	w.exec(`DELETE FROM notifications`)

	current := w.view(event, uuid.Nil)
	update := func(c booking.EventChanges) {
		t.Helper()
		if err := w.booking.UpdateEvent(w.ctx, event, c); err != nil {
			t.Fatal(err)
		}
	}

	// Saving the form with the same values, or changing only the text, is silent.
	update(booking.EventChanges{
		Title: new("Rapid night"), Description: new("Bring a clock."),
		Location: new("  " + strings.ReplaceAll(current.Location, " ", " \t") + " "),
		StartsAt: new(current.StartsAt.In(time.FixedZone("Almaty", 5*3600))),
	})
	if n := w.notifications(event, "event_changed"); n != 0 {
		t.Fatalf("%d announcements for no change of time or place", n)
	}
	if e := w.view(event, uuid.Nil); e.Title != "Rapid night" || e.Description != "Bring a clock." {
		t.Errorf("text was not saved: %+v", e)
	}

	update(booking.EventChanges{Location: new("Room 202")})
	if n := w.notifications(event, "event_changed"); n != 4 {
		t.Errorf("%d announcements of a new place, want 4: everyone registered, waiting or not", n)
	}
	update(booking.EventChanges{StartsAt: new(current.StartsAt.Add(time.Hour))})
	if n := w.number(`SELECT count(DISTINCT dedupe_key) FROM notifications WHERE kind = 'event_changed'`); n != 8 {
		t.Errorf("%d distinct keys after two changes, want 8", n)
	}
	var key, want string
	w.scan(`
		SELECT n.dedupe_key,
		       'event_changed:' || n.registration_id || ':' || (extract(epoch FROM e.updated_at) * 1000000)::bigint
		  FROM notifications n JOIN events e ON e.id = n.event_id
		 WHERE n.kind = 'event_changed'
		 ORDER BY n.created_at DESC LIMIT 1`)(&key, &want)
	if key != want {
		t.Errorf("dedupe key %s, want %s", key, want)
	}

	// Someone promoted by the same update is told once, and that message is sent
	// later, with the new place in it.
	w.exec(`DELETE FROM notifications`)
	update(booking.EventChanges{Capacity: new(3), Location: new("Main hall")})
	if n := w.notifications(event, "seat_promoted"); n != 1 {
		t.Errorf("%d promotion messages, want 1", n)
	}
	changed := w.ids(`SELECT user_id FROM notifications WHERE kind = 'event_changed'`)
	if len(changed) != 3 || slices.Contains(changed, users[2]) {
		t.Errorf("change announced to %v; the promoted student is %v", changed, users[2])
	}
	w.checkRules(event)
}

func TestUpdateEventRefusals(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	title := booking.EventChanges{Title: new("Rapid night")}

	started := w.event(5)
	w.begin(started)
	cancelled := w.event(5)
	if err := w.booking.CancelEvent(w.ctx, cancelled); err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		event uuid.UUID
		want  error
	}{
		"no such event": {uuid.New(), booking.ErrEventNotFound},
		"started":       {started, booking.ErrEventStarted},
		"cancelled":     {cancelled, booking.ErrEventCancelled},
	} {
		if err := w.booking.UpdateEvent(w.ctx, test.event, title); !errors.Is(err, test.want) {
			t.Errorf("%s: got %v, want %v", name, err, test.want)
		}
	}

	// An edit form sends the start back unchanged, which by now is in the past.
	sameStart := booking.EventChanges{StartsAt: new(w.view(started, uuid.Nil).StartsAt)}
	if err := w.booking.UpdateEvent(w.ctx, started, sameStart); !errors.Is(err, booking.ErrEventStarted) {
		t.Errorf("the old start sent back: %v", err)
	}

	open := w.event(5)
	err := w.booking.UpdateEvent(w.ctx, open, booking.EventChanges{
		StartsAt: new(time.Now().Add(-time.Hour)), Title: new("x"), Capacity: new(0),
	})
	var invalid *booking.ValidationError
	if !errors.As(err, &invalid) || invalid.Fields["startsAt"] == "" || invalid.Fields["title"] == "" || invalid.Fields["capacity"] == "" {
		t.Errorf("got %v", err)
	}
}

func TestCancelEvent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	event := w.event(2)
	users := w.users(4)
	w.registerAll(event, users)
	w.cancel(event, users[0]) // promotes users[2], leaving 2 seated and 1 waiting

	for range 2 { // cancelling twice changes nothing
		if err := w.booking.CancelEvent(w.ctx, event); err != nil {
			t.Fatal(err)
		}
	}
	if n := w.notifications(event, "event_cancelled"); n != 3 {
		t.Errorf("%d messages, want one for each of the 3 live registrations", n)
	}
	if n := w.number(`
		SELECT count(*) FROM notifications
		 WHERE kind = 'event_cancelled' AND dedupe_key = 'event_cancelled:' || registration_id`); n != 3 {
		t.Errorf("%d messages have the expected key", n)
	}
	if e := w.view(event, users[1]); e.Status != booking.EventCancelled || e.Registration == nil {
		t.Errorf("status %s, registration %v", e.Status, e.Registration)
	}

	started := w.event(2)
	w.begin(started)
	w.begin(event)
	if err := w.booking.CancelEvent(w.ctx, event); err != nil {
		t.Errorf("already called off, and past its start: %v", err)
	}
	if err := w.booking.CancelEvent(w.ctx, started); !errors.Is(err, booking.ErrEventStarted) {
		t.Errorf("started: %v", err)
	}
	if err := w.booking.CancelEvent(w.ctx, uuid.New()); !errors.Is(err, booking.ErrEventNotFound) {
		t.Errorf("unknown: %v", err)
	}
	w.checkRules(event)
}

// publishing tries to publish one more event for the world's club.
func (w *world) publishing() error {
	_, err := w.booking.CreateEvent(w.ctx, booking.NewEvent{
		ClubID: w.club, CreatedBy: w.organizer, Title: "One more", Location: "Room 101",
		StartsAt: time.Now().Add(time.Hour), Capacity: 5,
	})
	return err
}

// upcoming adds n upcoming events to the world's club without asking anyone.
func (w *world) upcoming(n int) {
	w.t.Helper()
	w.exec(`INSERT INTO events (club_id, title, location, starts_at, capacity, created_by)
		SELECT $1, 'Blitz night', 'Room 101', now() + interval '1 day', 5, $2 FROM generate_series(1, $3::int)`,
		w.club, w.organizer, n)
}

func TestAClubHasAtMost30UpcomingEvents(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.upcoming(28)
	started, calledOff := w.event(5), w.event(5)
	w.begin(started)
	if err := w.booking.CancelEvent(w.ctx, calledOff); err != nil {
		t.Fatal(err)
	}

	// Neither of those two counts, so there is room for two more.
	moved := w.event(5)
	if err := w.publishing(); err != nil {
		t.Fatalf("the 30th: %v", err)
	}
	if err := w.publishing(); !errors.Is(err, booking.ErrTooManyEvents) {
		t.Errorf("the 31st: %v", err)
	}
	// A new start is no way past the limit: an event that no longer counts can't be
	// changed, so it can't start counting again.
	later := booking.EventChanges{StartsAt: new(time.Now().Add(48 * time.Hour))}
	if err := w.booking.UpdateEvent(w.ctx, started, later); !errors.Is(err, booking.ErrEventStarted) {
		t.Errorf("moving a started event: %v", err)
	}
	if err := w.booking.UpdateEvent(w.ctx, calledOff, later); !errors.Is(err, booking.ErrEventCancelled) {
		t.Errorf("moving a cancelled event: %v", err)
	}
	if err := w.booking.UpdateEvent(w.ctx, moved, later); err != nil {
		t.Errorf("moving one of the 30: %v", err)
	}

	// The limit is each club's own.
	var other uuid.UUID
	w.scan(`INSERT INTO clubs (name, created_by) VALUES ('Go Club', $1) RETURNING id`, w.organizer)(&other)
	if _, err := w.booking.CreateEvent(w.ctx, booking.NewEvent{
		ClubID: other, CreatedBy: w.organizer, Title: "Go night", Location: "Room 101",
		StartsAt: time.Now().Add(time.Hour), Capacity: 5,
	}); err != nil {
		t.Errorf("another club: %v", err)
	}

	w.begin(moved)
	if err := w.publishing(); err != nil {
		t.Errorf("after one started: %v", err)
	}
}

func TestTwoRequestsAtOnceCantBothPublishThe30th(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.upcoming(29)

	// FOR UPDATE also holds back the INSERT, so both requests are under way before
	// either can finish, also in a program that took no lock of its own.
	release := w.hold(`SELECT 1 FROM clubs WHERE id = $1 FOR UPDATE`, w.club)
	answers := make(chan error)
	for range 2 {
		go func() { answers <- w.publishing() }()
	}
	w.waitForBlocked(2)
	release()

	first, second := <-answers, <-answers
	if first != nil {
		first, second = second, first
	}
	if first != nil || !errors.Is(second, booking.ErrTooManyEvents) {
		t.Errorf("got %v and %v, want one event and one refusal", first, second)
	}
	if n := w.number(`SELECT count(*) FROM events`); n != 30 {
		t.Errorf("%d events", n)
	}
}

// Answers are JSON, which writes a year with four digits, so a later start would
// break every list with that event in it. The database itself would take it.
func TestAStartThatNoAnswerCouldCarry(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	event := w.event(5)
	// The last hour of 9999 somewhere west of Greenwich is already the year 10000.
	start := time.Date(9999, 12, 31, 23, 0, 0, 0, time.FixedZone("west", -5*3600))

	_, createErr := w.booking.CreateEvent(w.ctx, booking.NewEvent{
		ClubID: w.club, CreatedBy: w.organizer, Title: "Far off", Location: "Room 101",
		StartsAt: start, Capacity: 5,
	})
	updateErr := w.booking.UpdateEvent(w.ctx, event, booking.EventChanges{StartsAt: &start})
	for what, err := range map[string]error{"publishing": createErr, "moving": updateErr} {
		var invalid *booking.ValidationError
		if !errors.As(err, &invalid) || invalid.Fields["startsAt"] == "" {
			t.Errorf("%s: %v", what, err)
		}
	}
	if n := w.number(`SELECT count(*) FROM events WHERE starts_at > '9999-01-01'`); n != 0 {
		t.Errorf("%d events so far off", n)
	}
}
