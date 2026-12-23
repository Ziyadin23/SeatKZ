package httpapi_test

import (
	"fmt"
	"strings"
	"testing"
)

// One evening from the new club to the closed door, with nothing but HTTP: no row
// is written or read behind the API's back.
func TestFromClubToDoorOverHTTP(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	aisha := a.student("Aisha")
	dana, aliya, arman := a.student("Dana"), a.student("Aliya"), a.student("Arman")

	club := aisha.createClub("Astronomy Society")
	event := found[eventBody](t, aisha.do("POST", clubPath(club)+"/events",
		`{"title":"Meteor night","location":"Roof","startsAt":"`+tomorrow()+`","capacity":2}`), 201)
	if listed := a.visitor().page(0, nil); len(listed.Items) != 1 || listed.Items[0].ID != event.ID {
		t.Fatalf("the new event isn't listed: %+v", listed)
	}

	first, _, third := dana.register(event.ID), aliya.register(event.ID), arman.register(event.ID)
	if first.TicketCode == nil || third.WaitlistPosition == nil || *third.WaitlistPosition != 1 {
		t.Fatalf("%+v %+v", first, third)
	}

	// attendance is the list as one line, "!" marking who came.
	attendance := func(want string) {
		t.Helper()
		var got []string
		for _, p := range items[attendeeBody](t, aisha.do("GET", eventPath(event.ID)+"/attendees", "")) {
			entry := p.Name + " " + p.Status
			if p.WaitlistPosition != nil {
				entry += fmt.Sprintf(" %d", *p.WaitlistPosition)
			}
			if p.CheckedInAt != nil {
				entry += " !"
			}
			got = append(got, entry)
		}
		if s := strings.Join(got, ", "); s != want {
			t.Errorf("attendance:\n got %s\nwant %s", s, want)
		}
	}
	attendance("Aliya confirmed, Dana confirmed, Arman waitlisted 1")

	expect(t, "cancel", aliya.do("DELETE", eventPath(event.ID)+"/registration", ""), 204, "")
	attendance("Arman confirmed, Dana confirmed")
	tickets := items[ticketBody](t, arman.do("GET", "/api/v1/me/registrations", ""))
	if len(tickets) != 1 || tickets[0].Registration.Status != "confirmed" || tickets[0].Registration.TicketCode == nil {
		t.Fatalf("Arman's ticket: %+v", tickets)
	}
	if left := items[ticketBody](t, aliya.do("GET", "/api/v1/me/registrations", "")); len(left) != 0 {
		t.Errorf("Aliya still has %d registrations", len(left))
	}

	checkIn := func(body, want string) {
		t.Helper()
		res := aisha.do("POST", eventPath(event.ID)+"/check-ins", body)
		if in := found[checkInBody](t, res, 200); in.Result != want {
			t.Errorf("check in %s: %s, want %s", body, in.Result, want)
		}
	}
	byCode := `{"ticketCode":"` + first.TicketCode.String() + `"}`
	byID := `{"registrationId":"` + third.ID.String() + `"}`
	checkIn(byCode, "checked_in")
	attendance("Arman confirmed, Dana confirmed !")
	checkIn(byCode, "already_checked_in")
	checkIn(byID, "checked_in")
	attendance("Arman confirmed !, Dana confirmed !")
	expect(t, "cancel after check-in", dana.do("DELETE", eventPath(event.ID)+"/registration", ""), 409, "already_checked_in")

	expect(t, "undo", aisha.do("DELETE", eventPath(event.ID)+"/check-ins/"+third.ID.String(), ""), 204, "")
	attendance("Arman confirmed, Dana confirmed !")
	checkIn(byID, "checked_in")
	attendance("Arman confirmed !, Dana confirmed !")

	end := found[eventBody](t, aisha.do("GET", eventPath(event.ID), ""), 200)
	if end.ConfirmedCount != 2 || end.WaitlistCount != 0 {
		t.Errorf("%+v", end)
	}
}
