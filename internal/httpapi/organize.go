package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/Ziyadin23/SeatKZ/internal/accounts"
	"github.com/Ziyadin23/SeatKZ/internal/booking"
	"github.com/Ziyadin23/SeatKZ/internal/clubs"
)

// What the organizers of a club do with its events. Every handler starts with
// managedClub or managedEvent.

type attendeeJSON struct {
	RegistrationID   uuid.UUID                  `json:"registrationId"`
	Name             string                     `json:"name"`
	TelegramUsername *string                    `json:"telegramUsername"`
	Status           booking.RegistrationStatus `json:"status"`
	WaitlistPosition *int                       `json:"waitlistPosition"`
	RegisteredAt     time.Time                  `json:"registeredAt"`
	CheckedInAt      *time.Time                 `json:"checkedInAt"`
}

// newAttendeeJSON has no ticket code to copy: booking.Attendee doesn't carry one,
// so an organizer's screen can never show somebody's ticket.
func newAttendeeJSON(a booking.Attendee) attendeeJSON {
	out := attendeeJSON{
		RegistrationID:   a.RegistrationID,
		Name:             a.Name,
		TelegramUsername: orNull(a.TelegramUsername),
		Status:           a.Status,
		RegisteredAt:     a.RegisteredAt.UTC(),
		CheckedInAt:      utc(a.CheckedInAt),
	}
	if a.Status == booking.StatusWaitlisted {
		out.WaitlistPosition = &a.WaitlistPosition
	}
	return out
}

// managedEvent returns the event in the path if the user organizes its club.
func (s *server) managedEvent(r *http.Request, user accounts.User) (booking.Event, error) {
	id, err := eventID(r)
	if err != nil {
		return booking.Event{}, err
	}
	event, err := s.Booking.Event(r.Context(), id, user.ID)
	if err != nil {
		return booking.Event{}, err
	}
	if !event.CanManage {
		return booking.Event{}, clubs.ErrNotOrganizer
	}
	return event, nil
}

func (s *server) writeEvent(w http.ResponseWriter, r *http.Request, status int, id, viewer uuid.UUID) error {
	event, err := s.Booking.Event(r.Context(), id, viewer)
	if err != nil {
		return err
	}
	writeJSON(w, status, newEventJSON(event))
	return nil
}

func (s *server) listClubEvents(w http.ResponseWriter, r *http.Request, user accounts.User) error {
	club, err := s.managedClub(r, user)
	if err != nil {
		return err
	}
	events, err := s.Booking.ClubEvents(r.Context(), club, user.ID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, listJSON[eventJSON]{each(events, newEventJSON)})
	return nil
}

func (s *server) createEvent(w http.ResponseWriter, r *http.Request, user accounts.User) error {
	club, err := s.managedClub(r, user)
	if err != nil {
		return err
	}
	// Pointers, to tell a field that was left out from one that is zero.
	var body struct {
		Title       *string    `json:"title"`
		Description string     `json:"description"`
		Location    *string    `json:"location"`
		StartsAt    *time.Time `json:"startsAt"`
		Capacity    *int       `json:"capacity"`
	}
	if err := readJSON(r, &body); err != nil {
		return err
	}
	missing := map[string]string{}
	if body.Title == nil {
		missing["title"] = "Give the event a title."
	}
	if body.Location == nil {
		missing["location"] = "Say where the event takes place."
	}
	if body.StartsAt == nil {
		missing["startsAt"] = "Choose a date and time."
	}
	if body.Capacity == nil {
		missing["capacity"] = "Choose how many seats there are."
	}
	if len(missing) > 0 {
		return validationFailed(missing)
	}
	if err := checkStart(body.StartsAt); err != nil {
		return err
	}
	id, err := s.Booking.CreateEvent(r.Context(), booking.NewEvent{
		ClubID: club, CreatedBy: user.ID,
		Title: *body.Title, Description: body.Description, Location: *body.Location,
		StartsAt: *body.StartsAt, Capacity: *body.Capacity,
	})
	if err != nil {
		return err
	}
	return s.writeEvent(w, r, http.StatusCreated, id, user.ID)
}

// checkStart refuses a time that no answer could carry: JSON writes a year with
// four digits. The database would take a later one, and then every list with that
// event in it would fail.
func checkStart(start *time.Time) error {
	if start != nil && start.UTC().Year() > 9999 {
		return validationFailed(map[string]string{"startsAt": "Choose an earlier date."})
	}
	return nil
}

// optional is a field of a change that may be left out, which means "as it is",
// but not be null.
type optional[T any] struct{ value *T }

func (o *optional[T]) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return errors.New("null where a value or nothing was expected")
	}
	return json.Unmarshal(b, &o.value)
}

func (s *server) updateEvent(w http.ResponseWriter, r *http.Request, user accounts.User) error {
	event, err := s.managedEvent(r, user)
	if err != nil {
		return err
	}
	var body struct {
		Title       optional[string]    `json:"title"`
		Description optional[string]    `json:"description"`
		Location    optional[string]    `json:"location"`
		StartsAt    optional[time.Time] `json:"startsAt"`
		Capacity    optional[int]       `json:"capacity"`
	}
	if err := readJSON(r, &body); err != nil {
		return err
	}
	changes := booking.EventChanges{
		Title:       body.Title.value,
		Description: body.Description.value,
		Location:    body.Location.value,
		StartsAt:    body.StartsAt.value,
		Capacity:    body.Capacity.value,
	}
	if changes == (booking.EventChanges{}) {
		return invalidRequest("Send at least one field to change.")
	}
	if err := checkStart(changes.StartsAt); err != nil {
		return err
	}
	if err := s.Booking.UpdateEvent(r.Context(), event.ID, changes); err != nil {
		return err
	}
	return s.writeEvent(w, r, http.StatusOK, event.ID, user.ID)
}

// capacityBelowConfirmed tells the organizer the lowest limit that would work. At
// least two seats are taken when this is said, because a limit under 1 is refused
// as a mistake in the request before the seats are looked at.
func capacityBelowConfirmed(taken int) *apiError {
	return &apiError{
		status: http.StatusConflict, code: "capacity_below_confirmed",
		message: fmt.Sprintf("%d seats are already taken, so set the limit to %d or more.", taken, taken),
	}
}

func (s *server) cancelEvent(w http.ResponseWriter, r *http.Request, user accounts.User) error {
	event, err := s.managedEvent(r, user)
	if err != nil {
		return err
	}
	if err := s.Booking.CancelEvent(r.Context(), event.ID); err != nil {
		return err
	}
	return s.writeEvent(w, r, http.StatusOK, event.ID, user.ID)
}

func (s *server) listAttendees(w http.ResponseWriter, r *http.Request, user accounts.User) error {
	event, err := s.managedEvent(r, user)
	if err != nil {
		return err
	}
	attendees, err := s.Booking.Attendees(r.Context(), event.ID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, listJSON[attendeeJSON]{each(attendees, newAttendeeJSON)})
	return nil
}

func (s *server) checkIn(w http.ResponseWriter, r *http.Request, user accounts.User) error {
	event, err := s.managedEvent(r, user)
	if err != nil {
		return err
	}
	// Strings, because a scanner may read any QR code there is, and that should be
	// answered with "no such ticket" rather than "bad request".
	var body struct {
		TicketCode     *string `json:"ticketCode"`
		RegistrationID *string `json:"registrationId"`
	}
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if (body.TicketCode == nil) == (body.RegistrationID == nil) {
		const what = "Scan a ticket or pick a name from the list, one of the two."
		return validationFailed(map[string]string{"ticketCode": what, "registrationId": what})
	}
	var ticket booking.Ticket
	text, id := body.TicketCode, &ticket.Code
	if text == nil {
		text, id = body.RegistrationID, &ticket.RegistrationID
	}
	if *id, err = uuid.Parse(*text); err != nil {
		return booking.ErrTicketNotFound
	}

	checked, err := s.Booking.CheckIn(r.Context(), event.ID, ticket, user.ID)
	if err != nil {
		return err
	}
	result := "checked_in"
	if checked.AlreadyCheckedIn {
		result = "already_checked_in"
	}
	writeJSON(w, http.StatusOK, struct {
		Result   string       `json:"result"`
		Attendee attendeeJSON `json:"attendee"`
	}{result, newAttendeeJSON(checked.Attendee)})
	return nil
}

func (s *server) undoCheckIn(w http.ResponseWriter, r *http.Request, user accounts.User) error {
	event, err := s.managedEvent(r, user)
	if err != nil {
		return err
	}
	// uuid.Nil, for something that isn't a UUID, names no registration.
	registration, _ := uuid.Parse(r.PathValue("registrationId"))
	if err := s.Booking.UndoCheckIn(r.Context(), event.ID, registration); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
