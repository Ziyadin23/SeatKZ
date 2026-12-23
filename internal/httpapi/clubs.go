package httpapi

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/Ziyadin23/SeatKZ/internal/accounts"
	"github.com/Ziyadin23/SeatKZ/internal/clubs"
)

type organizerJSON struct {
	ID               uuid.UUID `json:"id"`
	Name             string    `json:"name"`
	TelegramUsername *string   `json:"telegramUsername"`
}

type clubWithOrganizersJSON struct {
	ID         uuid.UUID       `json:"id"`
	Name       string          `json:"name"`
	Organizers []organizerJSON `json:"organizers"`
}

func newClubWithOrganizersJSON(c clubs.Club) clubWithOrganizersJSON {
	return clubWithOrganizersJSON{
		ID: c.ID, Name: c.Name,
		Organizers: each(c.Organizers, func(o clubs.Organizer) organizerJSON {
			return organizerJSON{ID: o.ID, Name: o.Name, TelegramUsername: orNull(o.TelegramUsername)}
		}),
	}
}

// managedClub returns the id of the club in the path if the user organizes it. It
// is called before anything else in the request is looked at, so that someone who
// may not do a thing learns nothing about what was wrong with their attempt.
func (s *server) managedClub(r *http.Request, user accounts.User) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue("clubId"))
	if err != nil {
		return uuid.Nil, clubs.ErrClubNotFound
	}
	return id, s.Clubs.CheckOrganizer(r.Context(), id, user.ID)
}

func (s *server) createClub(w http.ResponseWriter, r *http.Request, user accounts.User) error {
	var body struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &body); err != nil {
		return err
	}
	club, err := s.Clubs.Create(r.Context(), user.ID, body.Name)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, clubRefJSON{ID: club.ID, Name: club.Name})
	return nil
}

func (s *server) getClub(w http.ResponseWriter, r *http.Request, user accounts.User) error {
	id, err := s.managedClub(r, user)
	if err != nil {
		return err
	}
	club, err := s.Clubs.Get(r.Context(), id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, newClubWithOrganizersJSON(club))
	return nil
}

func (s *server) addOrganizer(w http.ResponseWriter, r *http.Request, user accounts.User) error {
	id, err := s.managedClub(r, user)
	if err != nil {
		return err
	}
	var body struct {
		TelegramUsername string `json:"telegramUsername"`
	}
	if err := readJSON(r, &body); err != nil {
		return err
	}
	club, err := s.Clubs.AddOrganizer(r.Context(), id, user.ID, body.TelegramUsername)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, newClubWithOrganizersJSON(club))
	return nil
}

func (s *server) removeOrganizer(w http.ResponseWriter, r *http.Request, user accounts.User) error {
	id, err := s.managedClub(r, user)
	if err != nil {
		return err
	}
	// Something that isn't a UUID names nobody, and so nobody who is an organizer:
	// Parse then returns uuid.Nil, which removes nothing.
	other, _ := uuid.Parse(r.PathValue("userId"))
	club, err := s.Clubs.RemoveOrganizer(r.Context(), id, user.ID, other)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, newClubWithOrganizersJSON(club))
	return nil
}
