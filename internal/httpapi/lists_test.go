package httpapi_test

import (
	"encoding/base64"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

type pageBody struct {
	Items      []eventBody `json:"items"`
	NextCursor *string     `json:"nextCursor"`
}

func (s student) page(limit int, cursor *string) pageBody {
	s.app.t.Helper()
	query := url.Values{}
	if limit > 0 {
		query.Set("limit", strconv.Itoa(limit))
	}
	if cursor != nil {
		query.Set("cursor", *cursor)
	}
	return found[pageBody](s.app.t, s.do("GET", "/api/v1/events?"+query.Encode(), ""), 200)
}

// eventsAt publishes n events that all start at the same moment.
func (a *app) eventsAt(n int, start time.Time) []uuid.UUID {
	a.t.Helper()
	ids := make([]uuid.UUID, n)
	for i := range ids {
		a.scan(`INSERT INTO events (club_id, title, location, starts_at, capacity, created_by)
			VALUES ($1, 'Blitz night', 'Room 101', $2, 5, $3) RETURNING id`, a.club, start, a.organizer)(&ids[i])
	}
	return ids
}

func ids(events []eventBody) []uuid.UUID {
	out := make([]uuid.UUID, len(events))
	for i, e := range events {
		out[i] = e.ID
	}
	return out
}

func TestListEvents(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	res := a.visitor().do("GET", "/api/v1/events", "")
	if res.status != 200 || strings.TrimSpace(string(res.body)) != `{"items":[],"nextCursor":null}` {
		t.Errorf("nothing to list: %d %s", res.status, res.body)
	}

	boss, dana, aliya := a.student("Organizer"), a.student("Dana"), a.student("Aliya")
	soon, later, started, off := a.event(1), a.event(5), a.event(5), a.event(5)
	a.exec(`UPDATE events SET starts_at = now() + interval '1 hour' WHERE id = $1`, soon)
	a.exec(`UPDATE events SET starts_at = now() WHERE id = $1`, started)
	a.exec(`UPDATE events SET cancelled_at = now() WHERE id = $1`, off)
	other := a.student("Rival").createClub("Debate Club")
	var debate uuid.UUID
	a.scan(`INSERT INTO events (club_id, title, location, starts_at, capacity, created_by)
		VALUES ($1, 'Debate', 'Hall', now() + interval '2 days', 1, $2) RETURNING id`, other, a.organizer)(&debate)
	dana.register(soon)
	aliya.register(soon)

	for _, test := range []struct {
		who    student
		manage []bool // soon, later, debate
		status string // of the registration for soon
	}{
		{a.visitor(), []bool{false, false, false}, ""},
		{boss, []bool{true, true, false}, ""},
		{dana, []bool{false, false, false}, "confirmed"},
		{aliya, []bool{false, false, false}, "waitlisted"},
	} {
		page := test.who.page(0, nil)
		if !slices.Equal(ids(page.Items), []uuid.UUID{soon, later, debate}) || page.NextCursor != nil {
			t.Fatalf("events %v, want the upcoming ones, the soonest first", ids(page.Items))
		}
		var manage []bool
		for _, e := range page.Items {
			manage = append(manage, e.CanManage)
		}
		if !slices.Equal(manage, test.manage) {
			t.Errorf("canManage %v, want %v", manage, test.manage)
		}
		mine := page.Items[0].MyRegistration
		if (mine == nil) != (test.status == "") || mine != nil && mine.Status != test.status {
			t.Errorf("myRegistration %+v, want %q", mine, test.status)
		}
		if mine != nil && (mine.TicketCode != nil) != (mine.Status == "confirmed") {
			t.Errorf("ticket code %v of a %s student", mine.TicketCode, mine.Status)
		}
		if mine != nil && (mine.WaitlistPosition != nil) != (mine.Status == "waitlisted") {
			t.Errorf("position %v of a %s student", mine.WaitlistPosition, mine.Status)
		}
		if page.Items[1].MyRegistration != nil || page.Items[0].Club.Name != "Chess Club" {
			t.Errorf("%+v", page.Items[:2])
		}
	}
}

func TestPagingThroughEventsThatStartTogether(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	all := a.eventsAt(25, time.Now().Add(time.Hour))

	for limit, sizes := range map[int][]int{7: {7, 7, 7, 4}, 5: {5, 5, 5, 5, 5}, 25: {25}, 100: {25}, 1: nil} {
		var seen []uuid.UUID
		var got []int
		var cursor *string
		for range 30 {
			page := a.visitor().page(limit, cursor)
			got = append(got, len(page.Items))
			seen = append(seen, ids(page.Items)...)
			if cursor = page.NextCursor; cursor == nil {
				break
			}
		}
		if sizes != nil && !slices.Equal(got, sizes) {
			t.Errorf("limit %d: pages of %v, want %v", limit, got, sizes)
		}
		slices.SortFunc(seen, func(x, y uuid.UUID) int { return strings.Compare(x.String(), y.String()) })
		want := slices.Clone(all)
		slices.SortFunc(want, func(x, y uuid.UUID) int { return strings.Compare(x.String(), y.String()) })
		if !slices.Equal(seen, want) {
			t.Errorf("limit %d: %d events seen, not each of the 25 once", limit, len(seen))
		}
	}
}

func TestPagingWhileEventsAreAdded(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	start := time.Now().Add(48 * time.Hour)
	original := a.eventsAt(25, start)

	seen := map[uuid.UUID]int{}
	var cursor *string
	for range 100 {
		page := a.visitor().page(7, cursor)
		for _, e := range page.Items {
			seen[e.ID]++
		}
		if cursor = page.NextCursor; cursor == nil {
			break
		}
		if len(seen) < 60 {
			// Before the place we are at, at it, and after it.
			a.eventsAt(3, start.Add(-time.Hour))
			a.eventsAt(3, start)
			a.eventsAt(2, start.Add(time.Hour))
		}
	}
	if cursor != nil {
		t.Fatal("never reached the last page")
	}
	for id, n := range seen {
		if n > 1 {
			t.Errorf("event %s came %d times", id, n)
		}
	}
	for _, id := range original {
		if seen[id] != 1 {
			t.Errorf("event %s, there from the start, came %d times", id, seen[id])
		}
	}
}

func TestDefaultPageSize(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.eventsAt(51, time.Now().Add(time.Hour))
	first := a.visitor().page(0, nil)
	if len(first.Items) != 50 || first.NextCursor == nil {
		t.Fatalf("%d events, cursor %v", len(first.Items), first.NextCursor)
	}
	if rest := a.visitor().page(0, first.NextCursor); len(rest.Items) != 1 || rest.NextCursor != nil {
		t.Errorf("%d more, cursor %v", len(rest.Items), rest.NextCursor)
	}
}

func TestListEventsRefusesWhatItCannotRead(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.eventsAt(2, time.Now().Add(time.Hour))
	good := *a.visitor().page(1, nil).NextCursor
	// What the API writes, which no client is meant to rely on.
	cursor := func(text string) string {
		return "cursor=" + base64.RawURLEncoding.EncodeToString([]byte(text))
	}
	const id = " 6f1c2a9e-0b7d-4c1e-9a53-2d8f4b6e7a10"

	for _, query := range []string{
		"cursor=nonsense", "cursor=%21%21", "cursor=" + good[:len(good)-1], "cursor=" + good + "AAAA",
		cursor(id), cursor("2030-01-01T00:00:00Z"), cursor("2030-01-01T00:00:00Z nobody"),
		cursor("tomorrow" + id), cursor("2030-13-01T00:00:00Z" + id),
		// Years that the database couldn't hold.
		cursor("10000-01-01T00:00:00Z" + id), cursor("300000-01-01T00:00:00Z" + id),
		"limit=0", "limit=101", "limit=-1", "limit=ten", "limit=1.5", "limit=99999999999999999999",
	} {
		expect(t, query, a.visitor().do("GET", "/api/v1/events?"+query, ""), 400, "invalid_request")
	}
	// The farthest times that can be written this way are ones it can hold.
	for _, at := range []string{"0000-01-01T00:00:00+23:59", "9999-12-31T23:59:59.999999-23:59"} {
		expect(t, at, a.visitor().do("GET", "/api/v1/events?"+cursor(at+id), ""), 200, "")
	}
}

type ticketBody struct {
	Registration struct {
		registration
		EventID     uuid.UUID `json:"eventId"`
		CheckedInAt *string   `json:"checkedInAt"`
	} `json:"registration"`
	Event struct {
		ID       uuid.UUID `json:"id"`
		Title    string    `json:"title"`
		Location string    `json:"location"`
		StartsAt string    `json:"startsAt"`
		Status   string    `json:"status"`
		Club     struct {
			Name string `json:"name"`
		} `json:"club"`
	} `json:"event"`
}

func TestListMyRegistrations(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	dana, aliya := a.student("Dana"), a.student("Aliya")
	path := "/api/v1/me/registrations"
	expect(t, "visitor", a.visitor().do("GET", path, ""), 401, "unauthenticated")
	if got := items[ticketBody](t, dana.do("GET", path, "")); len(got) != 0 {
		t.Errorf("%d registrations of a newcomer", len(got))
	}

	at := func(event uuid.UUID, offset string) {
		a.exec(`UPDATE events SET starts_at = now() + $2::interval WHERE id = $1`, event, offset)
	}
	nextWeek, tomorrow, calledOff, full := a.event(5), a.event(5), a.event(5), a.event(1)
	lastWeek, yesterday, quit, notMine := a.event(5), a.event(5), a.event(5), a.event(5)
	aliya.register(full)
	aliya.register(notMine)
	for _, event := range []uuid.UUID{nextWeek, lastWeek, tomorrow, yesterday, calledOff, full, quit} {
		dana.register(event)
	}
	expect(t, "quit", dana.do("DELETE", eventPath(quit)+"/registration", ""), 204, "")
	if err := a.booking.CancelEvent(a.ctx, calledOff); err != nil {
		t.Fatal(err)
	}
	at(tomorrow, "1 day")
	at(calledOff, "2 days")
	at(full, "3 days")
	at(nextWeek, "7 days")
	at(yesterday, "-1 day")
	at(lastWeek, "-7 days")

	got := items[ticketBody](t, dana.do("GET", path, ""))
	var order []uuid.UUID
	for _, ticket := range got {
		order = append(order, ticket.Event.ID)
		r, e := ticket.Registration, ticket.Event
		if r.EventID != e.ID || e.Title != "Blitz night" || e.Location != "Room 101" || e.Club.Name != "Chess Club" ||
			!strings.HasSuffix(e.StartsAt, "Z") {
			t.Errorf("%+v", ticket)
		}
		status := map[uuid.UUID]string{calledOff: "cancelled", yesterday: "started", lastWeek: "started"}[e.ID]
		if status == "" {
			status = "upcoming"
		}
		if e.Status != status {
			t.Errorf("status %s, want %s", e.Status, status)
		}
		waiting := e.ID == full
		if waiting && (r.Status != "waitlisted" || r.TicketCode != nil || r.WaitlistPosition == nil || *r.WaitlistPosition != 1) ||
			!waiting && (r.Status != "confirmed" || r.TicketCode == nil || r.WaitlistPosition != nil) {
			t.Errorf("%s: %+v", e.ID, r)
		}
	}
	// What is still to come, the soonest first; then the past, the latest first.
	if want := []uuid.UUID{tomorrow, calledOff, full, nextWeek, yesterday, lastWeek}; !slices.Equal(order, want) {
		t.Errorf("order %v, want %v", order, want)
	}
}

// The list is short enough to need no pages, and drops the oldest events first.
func TestListMyRegistrationsStopsAtAHundred(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	dana := a.student("Dana")
	old := a.eventsAt(98, time.Now().Add(-24*time.Hour))
	oldest := a.eventsAt(1, time.Now().Add(-48*time.Hour))
	coming := a.eventsAt(2, time.Now().Add(24*time.Hour))
	for _, event := range slices.Concat(old, oldest, coming) {
		a.exec(`INSERT INTO registrations (event_id, user_id, status, channel, confirmed_at)
			VALUES ($1, $2, 'confirmed', 'web', now())`, event, dana.id)
	}
	got := items[ticketBody](t, dana.do("GET", "/api/v1/me/registrations", ""))
	if len(got) != 100 || got[0].Event.Status != "upcoming" || got[1].Event.Status != "upcoming" {
		t.Fatalf("%d registrations", len(got))
	}
	for _, ticket := range got {
		if ticket.Event.ID == oldest[0] {
			t.Error("the oldest event was kept")
		}
	}
}
