package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/Ziyadin23/SeatKZ/internal/accounts"
	"github.com/Ziyadin23/SeatKZ/internal/booking"
	"github.com/Ziyadin23/SeatKZ/internal/clubs"
)

type handlerFunc func(http.ResponseWriter, *http.Request) error

func (s *server) handle(h handlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := h(w, r); err != nil {
			s.writeError(w, r, err)
		}
	})
}

// apiError is an error as the client sees it. Clients switch on code; message is
// one plain sentence for people.
type apiError struct {
	status  int
	code    string
	message string
	fields  map[string]string
}

func (e *apiError) Error() string { return e.code }

func (e *apiError) body() any {
	type detail struct {
		Code    string            `json:"code"`
		Message string            `json:"message"`
		Fields  map[string]string `json:"fields,omitempty"`
	}
	return struct {
		Error detail `json:"error"`
	}{detail{e.code, e.message, e.fields}}
}

var (
	errUnauthenticated = &apiError{status: http.StatusUnauthorized, code: "unauthenticated", message: "Log in first."}
	errCrossOrigin     = &apiError{status: http.StatusForbidden, code: "forbidden", message: "Requests from other websites aren't allowed."}
	errNotFound        = &apiError{status: http.StatusNotFound, code: "not_found", message: "There is nothing at this address."}
	errBusy            = &apiError{status: http.StatusServiceUnavailable, code: "busy", message: "Too many people at once. Please try again."}
	errInternal        = &apiError{status: http.StatusInternalServerError, code: "internal", message: "Something went wrong on our side."}
)

func invalidRequest(message string) error {
	return &apiError{status: http.StatusBadRequest, code: "invalid_request", message: message}
}

func validationFailed(fields map[string]string) *apiError {
	return &apiError{
		status: http.StatusUnprocessableEntity, code: "validation_failed",
		message: "Some fields need another look.", fields: fields,
	}
}

// refusals says how each refusal from the booking and clubs packages reads to a
// client.
var refusals = []struct {
	err error
	as  apiError
}{
	{booking.ErrEventNotFound, apiError{status: 404, code: "event_not_found", message: "There is no such event."}},
	{booking.ErrEventStarted, apiError{status: 409, code: "event_started", message: "The event has already started."}},
	{booking.ErrEventCancelled, apiError{status: 409, code: "event_cancelled", message: "The event was cancelled."}},
	{booking.ErrNotRegistered, apiError{status: 404, code: "not_registered", message: "You aren't registered for this event."}},
	{booking.ErrAlreadyCheckedIn, apiError{status: 409, code: "already_checked_in", message: "This ticket has already been used at the door."}},
	{booking.ErrCapacityBelowConfirmed, apiError{status: 409, code: "capacity_below_confirmed", message: "More seats than that are already taken."}},
	{booking.ErrTicketNotFound, apiError{status: 404, code: "ticket_not_found", message: "There is no such ticket."}},
	{booking.ErrTicketForAnotherEvent, apiError{status: 409, code: "ticket_for_another_event", message: "This ticket is for another event."}},
	{booking.ErrOnWaitlist, apiError{status: 409, code: "on_waitlist", message: "This person is on the waitlist and has no seat."}},
	{booking.ErrRegistrationCancelled, apiError{status: 409, code: "registration_cancelled", message: "This registration was cancelled."}},
	{booking.ErrTooManyEvents, apiError{status: 409, code: "too_many_events", message: "This club already has 30 upcoming events, the most it can have, so wait until one starts or call one off."}},
	{clubs.ErrClubNotFound, apiError{status: 404, code: "club_not_found", message: "There is no such club."}},
	{clubs.ErrNotOrganizer, apiError{status: 403, code: "forbidden", message: "Only this club's organizers can do this, so ask one of them to add you."}},
	{clubs.ErrNameTaken, apiError{status: 409, code: "club_name_taken", message: "Another club already has this name, so choose a different one."}},
	{clubs.ErrTooManyClubs, apiError{status: 409, code: "too_many_clubs", message: "You have already created 5 clubs, the most one person can, so use one of those."}},
	{clubs.ErrUserNotFound, apiError{status: 404, code: "user_not_found", message: "Nobody with this username has used SeatKZ yet, so ask them to log in once."}},
	{clubs.ErrLastOrganizer, apiError{status: 409, code: "last_organizer", message: "A club needs at least one organizer, so add someone else first."}},
	{clubs.ErrInvalidName, *validationFailed(map[string]string{"name": "Use 2 to 80 characters that can be seen."})},
	{clubs.ErrInvalidUsername, *validationFailed(map[string]string{"telegramUsername": "Type their Telegram username, with or without the @."})},
}

// toAPIError returns nil for an error that no client is meant to see.
func toAPIError(err error) *apiError {
	var known *apiError
	var invalid *booking.ValidationError
	var full *booking.CapacityError
	switch {
	case errors.As(err, &known):
		return known
	case errors.As(err, &invalid):
		return validationFailed(invalid.Fields)
	case errors.As(err, &full):
		return capacityBelowConfirmed(full.Confirmed)
	case errors.Is(err, accounts.ErrInvalidName):
		return validationFailed(map[string]string{"name": "Use 1 to 100 characters that can be seen."})
	// The deadline can also pass outside booking, while looking up the session.
	case errors.Is(err, booking.ErrBusy), errors.Is(err, context.DeadlineExceeded):
		return errBusy
	}
	for _, refusal := range refusals {
		if errors.Is(err, refusal.err) {
			return &refusal.as
		}
	}
	return nil
}

func (s *server) writeError(w http.ResponseWriter, r *http.Request, err error) {
	e := toAPIError(err)
	switch {
	case e == errBusy:
		w.Header().Set("Retry-After", "1")
		s.Logger.Warn("gave up waiting", "request_id", requestID(r.Context()), "error", err)
	case e == nil && errors.Is(r.Context().Err(), context.Canceled):
		// The browser went away and nobody will read the answer. Not our failure.
		e = errInternal
		s.Logger.Debug("request abandoned", "request_id", requestID(r.Context()), "error", err)
	case e == nil:
		e = errInternal
		s.Logger.Error("request failed", "request_id", requestID(r.Context()),
			"method", r.Method, "path", r.URL.Path, "error", err)
	}
	writeJSON(w, e.status, e.body())
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	// Answers depend on who is asking.
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	// The only failure left is a client that has gone, and nothing can be done then.
	_ = json.NewEncoder(w).Encode(body)
}

// readJSON decodes the request body into dst. It is strict: one JSON value, no
// unknown fields, no more than maxBody bytes.
func readJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	err := dec.Decode(dst)
	if err == nil {
		if _, err = dec.Token(); err == io.EOF {
			return nil
		}
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return invalidRequest("The request is too large.")
	}
	return invalidRequest("The request body isn't the JSON expected here.")
}
