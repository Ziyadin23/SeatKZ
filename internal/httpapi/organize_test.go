package httpapi_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// Every operation for organizers refuses in the same order: nobody logged in, then
// no such club or event, then somebody else's, and only then what is wrong with the
// request.
func TestOnlyTheClubsOwnOrganizersGetIn(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	boss, dana := a.student("Organizer"), a.student("Dana")
	// An organizer, but of another club.
	rival := a.student("Rival")
	rival.createClub("Debate Club")

	event := a.event(1)
	seated := dana.register(event)
	a.exec(`UPDATE users SET telegram_username = 'rival' WHERE id = $1`, rival.id)

	unchanged := func() string {
		var state string
		a.scan(`SELECT concat_ws(' ',
			(SELECT string_agg(concat_ws('/', title, location, capacity, confirmed_count, cancelled_at), ';') FROM events),
			(SELECT string_agg(club_id::text || user_id::text, ';' ORDER BY club_id, user_id) FROM club_organizers),
			(SELECT count(checked_in_at) FROM registrations))`)(&state)
		return state
	}
	before := unchanged()

	type operation struct {
		method, path, body string
		missing            string // the code when there is no such club or event
	}
	on := func(club, event uuid.UUID) map[string]operation {
		c, e := clubPath(club), eventPath(event)
		return map[string]operation{
			"getClub":       {"GET", c, "", "club_not_found"},
			"addOrganizer":  {"POST", c + "/organizers", `{"telegramUsername":"rival"}`, "club_not_found"},
			"removeOrg":     {"DELETE", c + "/organizers/" + boss.id.String(), "", "club_not_found"},
			"listClubEvent": {"GET", c + "/events", "", "club_not_found"},
			"createEvent": {"POST", c + "/events",
				`{"title":"Mine now","location":"Here","startsAt":"` + tomorrow() + `","capacity":3}`, "club_not_found"},
			"updateEvent": {"PATCH", e, `{"title":"Mine now","capacity":100}`, "event_not_found"},
			"cancelEvent": {"POST", e + "/cancel", "", "event_not_found"},
			"attendees":   {"GET", e + "/attendees", "", "event_not_found"},
			"checkIn":     {"POST", e + "/check-ins", `{"registrationId":"` + seated.ID.String() + `"}`, "event_not_found"},
			"undoCheckIn": {"DELETE", e + "/check-ins/" + seated.ID.String(), "", "event_not_found"},
		}
	}
	real := on(a.club, event)
	for name, op := range real {
		expect(t, name+", visitor", a.visitor().do(op.method, op.path, op.body), 401, "unauthenticated")
		expect(t, name+", rival", rival.do(op.method, op.path, op.body), 403, "forbidden")
		expect(t, name+", student", dana.do(op.method, op.path, op.body), 403, "forbidden")
		if op.body != "" {
			// Somebody who may not do it isn't told what is wrong with the attempt.
			for _, body := range []string{`{`, `{}`, `{"nonsense":1}`} {
				expect(t, name+", visitor "+body, a.visitor().do(op.method, op.path, body), 401, "unauthenticated")
				expect(t, name+", rival "+body, rival.do(op.method, op.path, body), 403, "forbidden")
			}
		}
	}
	for name, op := range on(uuid.New(), uuid.New()) {
		expect(t, name+", visitor, unknown", a.visitor().do(op.method, op.path, op.body), 401, "unauthenticated")
		expect(t, name+", unknown", boss.do(op.method, op.path, op.body), 404, op.missing)
		expect(t, name+", rival, unknown", rival.do(op.method, op.path, op.body), 404, op.missing)
		// The first id in the path is the one that says which club or event.
		garbled := strings.Replace(op.path, "/clubs/", "/clubs/x", 1)
		if strings.HasPrefix(op.path, "/api/v1/events/") {
			garbled = strings.Replace(op.path, "/events/", "/events/x", 1)
		}
		expect(t, name+", not a UUID", boss.do(op.method, garbled, op.body), 404, op.missing)
	}
	if after := unchanged(); after != before {
		t.Errorf("a refused request changed something:\n%s\n%s", before, after)
	}
}

func TestCreateEvent(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	boss := a.student("Organizer")
	path := clubPath(a.club) + "/events"

	start := time.Now().Add(48 * time.Hour).Truncate(time.Second)
	body := fmt.Sprintf(`{"title":"  Rapid night ","description":"Bring a clock.\nAnd a friend.",
		"location":"Room 202","startsAt":%q,"capacity":8}`,
		start.In(time.FixedZone("Almaty", 5*3600)).Format(time.RFC3339))
	e := found[eventBody](t, boss.do("POST", path, body), 201)
	if e.Title != "Rapid night" || e.Description != "Bring a clock.\nAnd a friend." || e.Location != "Room 202" ||
		e.Capacity != 8 || e.ConfirmedCount != 0 || e.WaitlistCount != 0 || e.Status != "upcoming" ||
		e.Club.ID != a.club || !e.CanManage || e.MyRegistration != nil {
		t.Errorf("%+v", e)
	}
	if e.StartsAt != start.UTC().Format(time.RFC3339) {
		t.Errorf("startsAt %s, want %s in UTC", e.StartsAt, start.UTC().Format(time.RFC3339))
	}
	// The description may be left out.
	plain := boss.do("POST", path, `{"title":"Blitz","location":"Hall","startsAt":"`+tomorrow()+`","capacity":1}`)
	if e := found[eventBody](t, plain, 201); e.Description != "" {
		t.Errorf("description: %q", e.Description)
	}

	good := map[string]any{"title": "Blitz", "location": "Hall", "startsAt": tomorrow(), "capacity": 5}
	with := func(field string, value any) string {
		changed := maps.Clone(good)
		changed[field] = value
		if value == nil {
			delete(changed, field)
		}
		b, _ := json.Marshal(changed)
		return string(b)
	}
	for _, test := range []struct {
		field string
		value any
	}{
		{"title", "ab"}, {"title", strings.Repeat("ә", 121)}, {"title", "a\x00b"},
		{"location", "a"}, {"location", strings.Repeat("a", 201)},
		{"description", strings.Repeat("я", 4001)},
		{"startsAt", time.Now().Add(-time.Minute).Format(time.RFC3339)},
		{"capacity", 0}, {"capacity", -1}, {"capacity", 10001},
		{"title", nil}, {"location", nil}, {"startsAt", nil}, {"capacity", nil},
	} {
		what := fmt.Sprintf("%s = %.20v", test.field, test.value)
		expectFields(t, what, boss.do("POST", path, with(test.field, test.value)), test.field)
	}
	expectFields(t, "nothing", boss.do("POST", path, `{}`), "title", "location", "startsAt", "capacity")

	for what, body := range map[string]string{
		"not JSON": `{"title":`,
		// Left out is the way to say nothing, here as when changing an event.
		"a null text":     `{"title":"Blitz","description":null,"location":"Hall","startsAt":"` + tomorrow() + `","capacity":5}`,
		"nothing":         ``,
		"an unknown one":  with("clubId", a.club),
		"a word":          with("capacity", "ten"),
		"half a seat":     with("capacity", 1.5),
		"a day, no time":  with("startsAt", "2030-01-01"),
		"a time, no zone": with("startsAt", "2030-01-01T10:00:00"),
	} {
		expect(t, what, boss.do("POST", path, body), 400, "invalid_request")
	}
	if n := a.number(`SELECT count(*) FROM events`); n != 2 {
		t.Errorf("%d events, want 2", n)
	}
}

func TestListClubEvents(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	boss := a.student("Organizer")
	path := clubPath(a.club) + "/events"
	if got := items[eventBody](t, boss.do("GET", path, "")); len(got) != 0 {
		t.Errorf("a new club has %d events", len(got))
	}

	past, soon, later, off := a.event(5), a.event(5), a.event(5), a.event(5)
	a.exec(`UPDATE events SET starts_at = now() - interval '1 day' WHERE id = $1`, past)
	a.exec(`UPDATE events SET starts_at = now() + interval '3 days' WHERE id = $1`, later)
	a.exec(`UPDATE events SET starts_at = now() + interval '2 days', cancelled_at = now() WHERE id = $1`, off)
	boss.register(soon)
	other := a.student("Rival").createClub("Debate Club")
	a.exec(`INSERT INTO events (club_id, title, location, starts_at, capacity, created_by)
		VALUES ($1, 'Not ours', 'Hall', now(), 1, $2)`, other, a.organizer)

	got := items[eventBody](t, boss.do("GET", path, ""))
	var order []uuid.UUID
	var all []string
	for _, e := range got {
		order = append(order, e.ID)
		all = append(all, e.Status)
		if !e.CanManage || (e.MyRegistration != nil) != (e.ID == soon) {
			t.Errorf("%s: canManage %v, myRegistration %v", e.Status, e.CanManage, e.MyRegistration)
		}
	}
	if !slices.Equal(order, []uuid.UUID{later, off, soon, past}) {
		t.Errorf("order %v, want the latest start first", all)
	}
	if !slices.Equal(all, []string{"upcoming", "cancelled", "upcoming", "started"}) {
		t.Errorf("statuses %v", all)
	}

	a.exec(`INSERT INTO events (club_id, title, location, starts_at, capacity, created_by)
		SELECT $1, 'Old one', 'Hall', now() - interval '10 days', 1, $2 FROM generate_series(1, 200)`,
		a.club, a.organizer)
	if got := items[eventBody](t, boss.do("GET", path, "")); len(got) != 200 || got[0].ID != later {
		t.Errorf("%d events, want the 200 latest", len(got))
	}
}

func TestUpdateEvent(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	boss := a.student("Organizer")
	event := a.event(3)
	path := eventPath(event)
	before := found[eventBody](t, boss.do("GET", path, ""), 200)

	// A field that is left out stays as it is.
	e := found[eventBody](t, boss.do("PATCH", path, `{"title":" Rapid night "}`), 200)
	if e.Title != "Rapid night" || e.Location != before.Location || e.StartsAt != before.StartsAt || e.Capacity != 3 {
		t.Errorf("%+v", e)
	}
	e = found[eventBody](t, boss.do("PATCH", path, `{"description":"Bring a clock.","location":"Main hall",
		"startsAt":"2031-05-01T18:00:00+05:00","capacity":4}`), 200)
	if e.Title != "Rapid night" || e.Description != "Bring a clock." || e.Location != "Main hall" ||
		e.StartsAt != "2031-05-01T13:00:00Z" || e.Capacity != 4 || !e.CanManage {
		t.Errorf("%+v", e)
	}

	for what, body := range map[string]string{
		"an empty object":  `{}`,
		"null":             `null`,
		"nothing":          ``,
		"not JSON":         `{"title":`,
		"an unknown field": `{"titel":"Blitz"}`,
		"a wrong type":     `{"capacity":"4"}`,
		"a null title":     `{"title":null}`,
		"a null text":      `{"title":"Fine","description":null}`,
		"a null place":     `{"location":null}`,
		"a null time":      `{"startsAt":null}`,
		"a null capacity":  `{"capacity":null}`,
		"a bad time":       `{"startsAt":"tomorrow"}`,
		"an array":         `[]`,
	} {
		expect(t, what, boss.do("PATCH", path, body), 400, "invalid_request")
	}
	for field, value := range map[string]string{
		"title":       `"ab"`,
		"description": `"` + strings.Repeat("a", 4001) + `"`,
		"location":    `"a\u0000b"`,
		"startsAt":    `"2020-01-01T00:00:00Z"`,
		"capacity":    `10001`,
	} {
		expectFields(t, field, boss.do("PATCH", path, `{"`+field+`":`+value+`}`), field)
	}
	if now := found[eventBody](t, boss.do("GET", path, ""), 200); now.Title != "Rapid night" || now.Capacity != 4 {
		t.Errorf("a refused change was made: %+v", now)
	}
}

func TestUpdateEventConflicts(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	boss := a.student("Organizer")
	event := a.event(3)
	for _, name := range []string{"Dana", "Aliya", "Arman"} {
		a.student(name).register(event)
	}

	// The organizer is told how low the limit can go.
	for capacity, want := range map[int]string{
		2: "3 seats are already taken, so set the limit to 3 or more.",
		1: "3 seats are already taken, so set the limit to 3 or more.",
	} {
		res := boss.do("PATCH", eventPath(event), fmt.Sprintf(`{"capacity":%d,"title":"Smaller"}`, capacity))
		expect(t, "too few", res, 409, "capacity_below_confirmed")
		var e errorBody
		decode(t, res, &e)
		if e.Error.Message != want {
			t.Errorf("message: %q, want %q", e.Error.Message, want)
		}
	}
	if e := found[eventBody](t, boss.do("GET", eventPath(event), ""), 200); e.Title != "Blitz night" || e.Capacity != 3 {
		t.Errorf("a refused change was made: %+v", e)
	}
	// As far down as the seats that are taken is fine.
	roomy := a.event(9)
	a.student("Dana").register(roomy)
	a.student("Aliya").register(roomy)
	if e := found[eventBody](t, boss.do("PATCH", eventPath(roomy), `{"capacity":2}`), 200); e.Capacity != 2 {
		t.Errorf("capacity %d", e.Capacity)
	}

	started := a.event(3)
	a.exec(`UPDATE events SET starts_at = now() - interval '1 minute' WHERE id = $1`, started)
	now := found[eventBody](t, boss.do("GET", eventPath(started), ""), 200)
	expect(t, "started", boss.do("PATCH", eventPath(started), `{"title":"Late"}`), 409, "event_started")
	// An edit form sends everything back, the old start too.
	whole := fmt.Sprintf(`{"title":"Late","location":%q,"startsAt":%q,"capacity":3}`, now.Location, now.StartsAt)
	expect(t, "started, whole form", boss.do("PATCH", eventPath(started), whole), 409, "event_started")

	off := a.event(3)
	found[eventBody](t, boss.do("POST", eventPath(off)+"/cancel", ""), 200)
	expect(t, "cancelled", boss.do("PATCH", eventPath(off), `{"title":"Back on"}`), 409, "event_cancelled")
	// What is wrong with the request comes before what the event's state forbids.
	expectFields(t, "cancelled, bad title", boss.do("PATCH", eventPath(off), `{"title":"a"}`), "title")
	expectFields(t, "started, past time", boss.do("PATCH", eventPath(started), `{"startsAt":"2020-01-01T00:00:00Z"}`), "startsAt")
}

func TestRaisingTheLimitMovesTheLineUp(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	boss := a.student("Organizer")
	event := a.event(1)
	var line []student
	for _, name := range []string{"Dana", "Aliya", "Arman", "Zhanna"} {
		s := a.student(name)
		s.register(event)
		line = append(line, s)
	}

	e := found[eventBody](t, boss.do("PATCH", eventPath(event), `{"capacity":3}`), 200)
	if e.Capacity != 3 || e.ConfirmedCount != 3 || e.WaitlistCount != 1 {
		t.Errorf("%+v", e)
	}
	for i, s := range line {
		mine := found[eventBody](t, s.do("GET", eventPath(event), ""), 200).MyRegistration
		switch {
		case i < 3 && (mine.Status != "confirmed" || mine.TicketCode == nil):
			t.Errorf("student %d has no seat: %+v", i, mine)
		case i == 3 && (mine.WaitlistPosition == nil || *mine.WaitlistPosition != 1):
			t.Errorf("student %d is not next: %+v", i, mine)
		}
	}
	if n := a.number(`SELECT count(*) FROM notifications WHERE event_id = $1 AND kind = 'seat_promoted'`, event); n != 2 {
		t.Errorf("%d people told, want 2", n)
	}
}

func TestCancelEvent(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	boss, dana := a.student("Organizer"), a.student("Dana")
	event := a.event(1)
	dana.register(event)
	path := eventPath(event) + "/cancel"

	for range 2 { // cancelling twice changes nothing and succeeds
		e := found[eventBody](t, boss.do("POST", path, ""), 200)
		if e.Status != "cancelled" || e.ConfirmedCount != 1 || !e.CanManage {
			t.Errorf("%+v", e)
		}
	}
	if n := a.number(`SELECT count(*) FROM notifications WHERE event_id = $1 AND kind = 'event_cancelled'`, event); n != 1 {
		t.Errorf("%d messages, want 1", n)
	}

	started := a.event(1)
	a.exec(`UPDATE events SET starts_at = now() WHERE id = $1`, started)
	expect(t, "started", boss.do("POST", eventPath(started)+"/cancel", ""), 409, "event_started")
	// A cancelled event stays cancellable after its start time: it changes nothing.
	a.exec(`UPDATE events SET starts_at = now() - interval '1 hour' WHERE id = $1`, event)
	expect(t, "cancelled, then started", boss.do("POST", path, ""), 200, "")
}

func TestListAttendees(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	boss := a.student("Organizer")
	event := a.event(5)
	path := eventPath(event) + "/attendees"
	if got := items[attendeeBody](t, boss.do("GET", path, "")); len(got) != 0 {
		t.Errorf("%d attendees of a new event", len(got))
	}

	// Registered in an order that is neither the right one nor the order by bytes.
	// Ә comes right after А, and І after Е; by bytes І would come first.
	seated := []string{"Zhanna", "Әлия", "Ілияс", "asel", "Айгерім"}
	students := map[string]student{}
	var codes []string
	for _, name := range seated {
		students[name] = a.student(name)
		codes = append(codes, students[name].register(event).TicketCode.String())
	}
	for _, name := range []string{"Yerlan", "Quit", "Бота", "Ali"} {
		students[name] = a.student(name)
		students[name].register(event)
	}
	students["Quit"].do("DELETE", eventPath(event)+"/registration", "")
	a.exec(`UPDATE users SET telegram_username = 'zhanna_k' WHERE name = 'Zhanna'`)

	res := boss.do("GET", path, "")
	got := items[attendeeBody](t, res)
	var names []string
	for _, p := range got {
		names = append(names, p.Name)
	}
	want := []string{"asel", "Zhanna", "Айгерім", "Әлия", "Ілияс", "Yerlan", "Бота", "Ali"}
	if !slices.Equal(names, want) {
		t.Fatalf("order %v, want %v: seats by name, then the line in order", names, want)
	}
	for i, p := range got {
		switch {
		case i < 5 && (p.Status != "confirmed" || p.WaitlistPosition != nil):
			t.Errorf("%s: %s %v", p.Name, p.Status, p.WaitlistPosition)
		case i >= 5 && (p.Status != "waitlisted" || p.WaitlistPosition == nil || *p.WaitlistPosition != i-4):
			t.Errorf("%s: %s %v, want place %d", p.Name, p.Status, p.WaitlistPosition, i-4)
		}
		if (p.TelegramUsername != nil) != (p.Name == "Zhanna") || p.CheckedInAt != nil {
			t.Errorf("%s: %v %v", p.Name, p.TelegramUsername, p.CheckedInAt)
		}
	}
	noTicketCodes(t, res, codes...)
}

// noTicketCodes checks that an answer for an organizer doesn't give a ticket away.
func noTicketCodes(t *testing.T, res response, codes ...string) {
	t.Helper()
	for _, code := range codes {
		if strings.Contains(string(res.body), code) {
			t.Errorf("the answer holds a ticket code: %s", res.body)
		}
	}
	// A successful answer doesn't even have a field for one.
	if res.status == 200 && strings.Contains(string(res.body), "ticketCode") {
		t.Errorf("the answer has a ticket code field: %s", res.body)
	}
}

type checkInBody struct {
	Result   string       `json:"result"`
	Attendee attendeeBody `json:"attendee"`
}

func TestCheckIn(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	boss, dana, aliya := a.student("Organizer"), a.student("Dana"), a.student("Aliya")
	event := a.event(2)
	first, second := dana.register(event), aliya.register(event)
	codes := []string{first.TicketCode.String(), second.TicketCode.String()}
	path := eventPath(event) + "/check-ins"

	for _, test := range []struct{ name, body string }{
		{"Dana", `{"ticketCode":"` + codes[0] + `"}`},
		{"Aliya", `{"registrationId":"` + second.ID.String() + `"}`},
	} {
		res := boss.do("POST", path, test.body)
		in := found[checkInBody](t, res, 200)
		if in.Result != "checked_in" || in.Attendee.Name != test.name || in.Attendee.Status != "confirmed" ||
			in.Attendee.CheckedInAt == nil || in.Attendee.WaitlistPosition != nil {
			t.Errorf("first scan of %s: %s", test.name, res.body)
		}
		noTicketCodes(t, res, codes...)

		res = boss.do("POST", path, test.body)
		again := found[checkInBody](t, res, 200)
		if again.Result != "already_checked_in" || again.Attendee.RegistrationID != in.Attendee.RegistrationID ||
			*again.Attendee.CheckedInAt != *in.Attendee.CheckedInAt {
			t.Errorf("second scan of %s: %s", test.name, res.body)
		}
		noTicketCodes(t, res, codes...)
	}
	if n := a.number(`SELECT count(*) FROM registrations WHERE checked_in_by = $1`, boss.id); n != 2 {
		t.Errorf("%d check-ins record who did them", n)
	}
	noTicketCodes(t, boss.do("GET", eventPath(event)+"/attendees", ""), codes...)

	for what, body := range map[string]string{
		"neither":   `{}`,
		"null":      `null`,
		"two nulls": `{"ticketCode":null,"registrationId":null}`,
		"both":      `{"ticketCode":"` + codes[0] + `","registrationId":"` + first.ID.String() + `"}`,
	} {
		res := boss.do("POST", path, body)
		expectFields(t, what, res, "ticketCode", "registrationId")
		noTicketCodes(t, res, codes...)
	}
	for _, body := range []string{``, `{`, `{"ticketCode":5}`, `{"code":"x"}`} {
		expect(t, body, boss.do("POST", path, body), 400, "invalid_request")
	}

	// A scanner reads whatever QR code it is shown.
	for _, body := range []string{
		`{"ticketCode":"https://example.com/menu"}`, `{"ticketCode":""}`,
		`{"ticketCode":"` + uuid.NewString() + `"}`,
		`{"registrationId":"` + uuid.NewString() + `"}`,
		`{"registrationId":"5"}`,
		// A registration's id is not its ticket, nor the other way round.
		`{"ticketCode":"` + first.ID.String() + `"}`,
		`{"registrationId":"` + codes[0] + `"}`,
	} {
		res := boss.do("POST", path, body)
		expect(t, body, res, 404, "ticket_not_found")
	}
}

func TestCheckInConflicts(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	boss, dana, aliya, arman := a.student("Organizer"), a.student("Dana"), a.student("Aliya"), a.student("Arman")
	event := a.event(1)
	seated, waiting := dana.register(event), aliya.register(event)
	gone := arman.register(event)
	arman.do("DELETE", eventPath(event)+"/registration", "")
	other := a.event(2)
	elsewhere := dana.register(other)
	// Someone who had a seat, and so a QR code, and then gave it up.
	regretted := aliya.register(other)
	aliya.do("DELETE", eventPath(other)+"/registration", "")

	check := func(event uuid.UUID, field string, id any) response {
		return boss.do("POST", eventPath(event)+"/check-ins", fmt.Sprintf(`{%q:"%v"}`, field, id))
	}
	for what, test := range map[string]struct {
		res  response
		code string
	}{
		"another event's ticket": {check(event, "ticketCode", elsewhere.TicketCode), "ticket_for_another_event"},
		"another event's row":    {check(event, "registrationId", elsewhere.ID), "ticket_for_another_event"},
		"waiting":                {check(event, "registrationId", waiting.ID), "on_waitlist"},
		"cancelled":              {check(event, "registrationId", gone.ID), "registration_cancelled"},
		"a cancelled ticket":     {check(other, "ticketCode", regretted.TicketCode), "registration_cancelled"},
	} {
		expect(t, what, test.res, 409, test.code)
		noTicketCodes(t, test.res, seated.TicketCode.String(), elsewhere.TicketCode.String())
	}

	found[eventBody](t, boss.do("POST", eventPath(event)+"/cancel", ""), 200)
	expect(t, "event cancelled", check(event, "ticketCode", seated.TicketCode), 409, "event_cancelled")
	expectFields(t, "cancelled, bad request", boss.do("POST", eventPath(event)+"/check-ins", `{}`),
		"ticketCode", "registrationId")
	if n := a.number(`SELECT count(*) FROM registrations WHERE checked_in_at IS NOT NULL`); n != 0 {
		t.Errorf("%d check-ins were recorded", n)
	}
}

func TestUndoCheckIn(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	boss, dana, aliya := a.student("Organizer"), a.student("Dana"), a.student("Aliya")
	event, other := a.event(2), a.event(2)
	reg, never, elsewhere := dana.register(event), aliya.register(event), dana.register(other)
	path := eventPath(event) + "/check-ins"
	body := `{"registrationId":"` + reg.ID.String() + `"}`
	found[checkInBody](t, boss.do("POST", path, body), 200)

	for range 2 { // undoing what isn't checked in succeeds too
		expect(t, "undo", boss.do("DELETE", path+"/"+reg.ID.String(), ""), 204, "")
	}
	expect(t, "never checked in", boss.do("DELETE", path+"/"+never.ID.String(), ""), 204, "")
	for _, id := range []string{elsewhere.ID.String(), uuid.NewString(), "dana"} {
		expect(t, "undo "+id, boss.do("DELETE", path+"/"+id, ""), 404, "ticket_not_found")
	}
	if in := found[checkInBody](t, boss.do("POST", path, body), 200); in.Result != "checked_in" {
		t.Errorf("after undo the next scan should count: %s", in.Result)
	}
}

// JSON writes a year with four digits. An event later than that could be saved, but
// no answer could carry it, and every list with it in it would fail.
func TestAStartTooFarAheadIsRefused(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	boss := a.student("Organizer")
	event := a.event(3)

	// The last evening of 9999, west of Greenwich, is already the year 10000 in UTC.
	const tooFar = `"9999-12-31T23:00:00-05:00"`
	expectFields(t, "create", boss.do("POST", clubPath(a.club)+"/events",
		`{"title":"Far","location":"Hall","startsAt":`+tooFar+`,"capacity":3}`), "startsAt")
	expectFields(t, "change", boss.do("PATCH", eventPath(event), `{"startsAt":`+tooFar+`}`), "startsAt")
	// send checks that the list is still the list the contract describes.
	if got := items[eventBody](t, a.visitor().do("GET", "/api/v1/events", "")); len(got) != 1 {
		t.Errorf("%d events in the list", len(got))
	}
	// The last year that can be written is fine.
	expect(t, "9999", boss.do("PATCH", eventPath(event), `{"startsAt":"9999-12-31T23:00:00Z"}`), 200, "")
}

func TestAFullCalendarRefusesAnotherEvent(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	boss := a.student("Organizer")
	a.eventsAt(30, time.Now().Add(time.Hour))

	res := boss.do("POST", clubPath(a.club)+"/events",
		`{"title":"One more","location":"Hall","startsAt":"`+tomorrow()+`","capacity":5}`)
	expect(t, "the 31st", res, 409, "too_many_events")
	var e errorBody
	decode(t, res, &e)
	// The message says what to do about it.
	if !strings.Contains(e.Error.Message, "30") || !strings.Contains(e.Error.Message, "call one off") {
		t.Errorf("message: %q", e.Error.Message)
	}
}

// Names, titles and places are one line that somebody can read. A description may
// have several lines.
func TestTextsThatNobodyCouldRead(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	boss := a.student("Organizer")
	events := clubPath(a.club) + "/events"
	event := a.event(5)
	quoted := func(s string) string {
		b, _ := json.Marshal(s)
		return string(b)
	}
	newEvent := func(title, location, description string) string {
		return fmt.Sprintf(`{"title":%s,"location":%s,"description":%s,"startsAt":%q,"capacity":5}`,
			quoted(title), quoted(location), quoted(description), tomorrow())
	}

	for _, bad := range []string{"\u200b\u200b\u200b", "Room\x1b101"} {
		expectFields(t, "name "+quoted(bad), boss.do("PATCH", "/api/v1/me", `{"name":`+quoted(bad)+`}`), "name")
		expectFields(t, "club "+quoted(bad), boss.do("POST", "/api/v1/clubs", `{"name":`+quoted(bad)+`}`), "name")
		expectFields(t, "new event "+quoted(bad), boss.do("POST", events, newEvent(bad, bad, "")), "title", "location")
		expectFields(t, "change "+quoted(bad), boss.do("PATCH", eventPath(event),
			`{"title":`+quoted(bad)+`,"location":`+quoted(bad)+`}`), "title", "location")
	}

	// In a text of one line, white space of any kind is stored as one space.
	const spaced, tidy = "\tRoom \u00a0\r\n101 ", "Room 101"
	named := found[struct{ Name string }](t, boss.do("PATCH", "/api/v1/me", `{"name":`+quoted(spaced)+`}`), 200)
	club := found[struct{ Name string }](t, boss.do("POST", "/api/v1/clubs", `{"name":`+quoted(spaced)+`}`), 201)
	made := found[eventBody](t, boss.do("POST", events, newEvent(spaced, spaced, "")), 201)
	changed := found[eventBody](t, boss.do("PATCH", eventPath(event),
		`{"title":`+quoted(spaced)+`,"location":`+quoted(spaced)+`}`), 200)
	for _, got := range []string{named.Name, club.Name, made.Title, made.Location, changed.Title, changed.Location} {
		if got != tidy {
			t.Errorf("%q was stored as %q, want %q", spaced, got, tidy)
		}
	}

	// In a description, line breaks, as a browser or another system writes them, and tabs stay.
	const lines = "Bring:\n\t- a clock\r\n\t- a friend 👨\u200d👩\u200d👧"
	got := found[eventBody](t, boss.do("POST", events, newEvent("Шахмат түні", "Зал ١", lines)), 201)
	if got.Description != lines || got.Title != "Шахмат түні" {
		t.Errorf("%q, %q", got.Title, got.Description)
	}
	for _, bad := range []string{"a\x1bb", "a\x00b", "a\vb"} {
		expectFields(t, "description "+quoted(bad), boss.do("POST", events, newEvent("Blitz", "Hall", bad)), "description")
		expectFields(t, "description "+quoted(bad),
			boss.do("PATCH", eventPath(event), `{"description":`+quoted(bad)+`}`), "description")
	}
}
