package httpapi

import (
	"encoding/base64"
	"encoding/binary"
	"net/http"
	"strconv"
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

// A cursor is the position after a page: the start in microseconds, which is as
// fine as the database keeps time, and the event's id. Clients are told nothing
// about what is inside, so it can change.
const cursorSize = 8 + len(uuid.UUID{})

func cursor(p booking.Position) string {
	b := binary.BigEndian.AppendUint64(make([]byte, 0, cursorSize), uint64(p.StartsAt.UnixMicro()))
	return base64.RawURLEncoding.EncodeToString(append(b, p.ID[:]...))
}

func parseCursor(s string) (booking.Position, bool) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || len(b) != cursorSize {
		return booking.Position{}, false
	}
	start := time.UnixMicro(int64(binary.BigEndian.Uint64(b))).UTC()
	// A made-up number can name a time that the database can't hold.
	if year := start.Year(); year < 1 || year > 9999 {
		return booking.Position{}, false
	}
	return booking.Position{StartsAt: start, ID: uuid.UUID(b[8:])}, true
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
