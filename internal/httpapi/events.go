package httpapi

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/Ziyadin23/SeatKZ/internal/accounts"
	"github.com/Ziyadin23/SeatKZ/internal/booking"
)

type registrationJSON struct {
	ID               uuid.UUID                  `json:"id"`
	EventID          uuid.UUID                  `json:"eventId"`
	Status           booking.RegistrationStatus `json:"status"`
	WaitlistPosition *int                       `json:"waitlistPosition"`
	TicketCode       *uuid.UUID                 `json:"ticketCode"`
	RegisteredAt     time.Time                  `json:"registeredAt"`
	CheckedInAt      *time.Time                 `json:"checkedInAt"`
}

func newRegistrationJSON(r booking.Registration) registrationJSON {
	out := registrationJSON{
		ID:           r.ID,
		EventID:      r.EventID,
		Status:       r.Status,
		RegisteredAt: r.RegisteredAt.UTC(),
		CheckedInAt:  utc(r.CheckedInAt),
	}
	if r.Status == booking.StatusWaitlisted {
		out.WaitlistPosition = &r.WaitlistPosition
	}
	if r.TicketCode != uuid.Nil {
		out.TicketCode = &r.TicketCode
	}
	return out
}

type eventJSON struct {
	ID             uuid.UUID           `json:"id"`
	Club           clubRefJSON         `json:"club"`
	Title          string              `json:"title"`
	Description    string              `json:"description"`
	Location       string              `json:"location"`
	StartsAt       time.Time           `json:"startsAt"`
	Status         booking.EventStatus `json:"status"`
	Capacity       int                 `json:"capacity"`
	ConfirmedCount int                 `json:"confirmedCount"`
	WaitlistCount  int                 `json:"waitlistCount"`
	MyRegistration *registrationJSON   `json:"myRegistration"`
	CanManage      bool                `json:"canManage"`
}

func newEventJSON(e booking.Event) eventJSON {
	out := eventJSON{
		ID:             e.ID,
		Club:           clubRefJSON{ID: e.ClubID, Name: e.ClubName},
		Title:          e.Title,
		Description:    e.Description,
		Location:       e.Location,
		StartsAt:       e.StartsAt.UTC(),
		Status:         e.Status,
		Capacity:       e.Capacity,
		ConfirmedCount: e.ConfirmedCount,
		WaitlistCount:  e.WaitlistCount,
		CanManage:      e.CanManage,
	}
	if e.Registration != nil {
		reg := newRegistrationJSON(*e.Registration)
		out.MyRegistration = &reg
	}
	return out
}

func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// eventID reads the id from the path. Something that isn't a UUID names no event.
func eventID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue("eventId"))
	if err != nil {
		return uuid.Nil, booking.ErrEventNotFound
	}
	return id, nil
}

func (s *server) getEvent(w http.ResponseWriter, r *http.Request) error {
	id, err := eventID(r)
	if err != nil {
		return err
	}
	viewer, _ := currentUser(r.Context()) // uuid.Nil for a visitor
	event, err := s.Booking.Event(r.Context(), id, viewer.ID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, newEventJSON(event))
	return nil
}

func (s *server) register(w http.ResponseWriter, r *http.Request, user accounts.User) error {
	id, err := eventID(r)
	if err != nil {
		return err
	}
	reg, created, err := s.Booking.Register(r.Context(), id, user.ID, booking.ChannelWeb)
	if err != nil {
		return err
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, newRegistrationJSON(reg))
	return nil
}

func (s *server) cancelRegistration(w http.ResponseWriter, r *http.Request, user accounts.User) error {
	id, err := eventID(r)
	if err != nil {
		return err
	}
	if err := s.Booking.CancelRegistration(r.Context(), id, user.ID); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
