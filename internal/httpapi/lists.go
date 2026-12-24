package httpapi

import (
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Ziyadin23/SeatKZ/internal/accounts"
	"github.com/Ziyadin23/SeatKZ/internal/booking"
)

// The sizes of a page of events, as openapi.yaml gives them.
const (
	defaultPage = 50
	maxPage     = 100
)

type listJSON[T any] struct {
	Items []T `json:"items"`
}

// each turns every element with f. The result is [] and not null when there are none.
func each[A, B any](in []A, f func(A) B) []B {
	out := make([]B, len(in))
	for i, a := range in {
		out[i] = f(a)
	}
	return out
}

func (s *server) listEvents(w http.ResponseWriter, r *http.Request) error {
	query := r.URL.Query()
	limit := defaultPage
	if raw := query.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxPage {
			return invalidRequest("Ask for 1 to 100 events at a time.")
		}
		limit = n
	}
	var after booking.Position
	if raw := query.Get("cursor"); raw != "" {
		var ok bool
		if after, ok = parseCursor(raw); !ok {
			return invalidRequest("This link to a page is broken, so start again from the first page.")
		}
	}

	viewer, _ := currentUser(r.Context()) // uuid.Nil for a visitor
	events, next, err := s.Booking.UpcomingEvents(r.Context(), viewer.ID, after, limit)
	if err != nil {
		return err
	}
	var nextCursor *string
	if next != nil {
		c := cursor(*next)
		nextCursor = &c
	}
	writeJSON(w, http.StatusOK, struct {
		Items      []eventJSON `json:"items"`
		NextCursor *string     `json:"nextCursor"`
	}{each(events, newEventJSON), nextCursor})
	return nil
}

// A cursor is the position after a page, written as the start and the id of the
// last event: "2030-01-02T13:00:00.000001Z 6f1c…". The start keeps its
// microseconds, which is as fine as the database keeps time. It is in base64 so
// that clients treat it as one opaque word, and it can change.
func cursor(p booking.Position) string {
	text := p.StartsAt.UTC().Format(time.RFC3339Nano) + " " + p.ID.String()
	return base64.RawURLEncoding.EncodeToString([]byte(text))
}

func parseCursor(s string) (booking.Position, bool) {
	text, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return booking.Position{}, false
	}
	at, id, _ := strings.Cut(string(text), " ")
	// Only a year of four digits can be read, so a time that passes here is one
	// that the database can hold.
	start, startErr := time.Parse(time.RFC3339Nano, at)
	event, idErr := uuid.Parse(id)
	if startErr != nil || idErr != nil {
		return booking.Position{}, false
	}
	return booking.Position{StartsAt: start, ID: event}, true
}

// ticketEventJSON is what a ticket says about its event.
type ticketEventJSON struct {
	ID       uuid.UUID           `json:"id"`
	Title    string              `json:"title"`
	Club     clubRefJSON         `json:"club"`
	Location string              `json:"location"`
	StartsAt time.Time           `json:"startsAt"`
	Status   booking.EventStatus `json:"status"`
}

type ticketJSON struct {
	Registration registrationJSON `json:"registration"`
	Event        ticketEventJSON  `json:"event"`
}

// newTicketJSON needs an event that carries the viewer's registration, as every one
// from booking.MyEvents does.
func newTicketJSON(e booking.Event) ticketJSON {
	return ticketJSON{
		Registration: newRegistrationJSON(*e.Registration),
		Event: ticketEventJSON{
			ID: e.ID, Title: e.Title, Club: clubRefJSON{ID: e.ClubID, Name: e.ClubName},
			Location: e.Location, StartsAt: e.StartsAt.UTC(), Status: e.Status,
		},
	}
}

func (s *server) listMyRegistrations(w http.ResponseWriter, r *http.Request, user accounts.User) error {
	events, err := s.Booking.MyEvents(r.Context(), user.ID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, listJSON[ticketJSON]{each(events, newTicketJSON)})
	return nil
}
