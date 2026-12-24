package httpapi

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/Ziyadin23/SeatKZ/internal/accounts"
)

type clubRefJSON struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type meJSON struct {
	ID               uuid.UUID     `json:"id"`
	Name             string        `json:"name"`
	TelegramUsername *string       `json:"telegramUsername"`
	Clubs            []clubRefJSON `json:"clubs"`
}

func (s *server) getConfig(w http.ResponseWriter, r *http.Request) error {
	// Asked now and not at start, because a zone may move its clock for the summer.
	_, offset := time.Now().In(s.zone).Zone() // in seconds
	writeJSON(w, http.StatusOK, struct {
		TelegramLogin    bool    `json:"telegramLogin"`
		DevLogin         bool    `json:"devLogin"`
		BotUsername      *string `json:"botUsername"`
		Timezone         string  `json:"timezone"`
		UTCOffsetMinutes int     `json:"utcOffsetMinutes"`
	}{s.TelegramLogin, s.DevLogin, orNull(s.BotUsername), s.Timezone, offset / 60})
	return nil
}

func (s *server) devLogin(w http.ResponseWriter, r *http.Request) error {
	if !s.DevLogin {
		return errNotFound
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &body); err != nil {
		return err
	}
	user, err := s.Accounts.UpsertDevUser(r.Context(), body.Name)
	if err != nil {
		return err
	}
	token, err := s.Accounts.CreateSession(r.Context(), user.ID)
	if err != nil {
		return err
	}
	http.SetCookie(w, s.cookie(token, int(accounts.SessionLifetime.Seconds())))
	return s.writeMe(w, r, user)
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) error {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		if err := s.Accounts.DeleteSession(r.Context(), cookie.Value); err != nil {
			return err
		}
	}
	http.SetCookie(w, s.cookie("", -1))
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *server) getMe(w http.ResponseWriter, r *http.Request, user accounts.User) error {
	return s.writeMe(w, r, user)
}

func (s *server) updateMe(w http.ResponseWriter, r *http.Request, user accounts.User) error {
	var body struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &body); err != nil {
		return err
	}
	user, err := s.Accounts.Rename(r.Context(), user.ID, body.Name)
	if err != nil {
		return err
	}
	return s.writeMe(w, r, user)
}

func (s *server) writeMe(w http.ResponseWriter, r *http.Request, user accounts.User) error {
	clubs, err := s.Accounts.Clubs(r.Context(), user.ID)
	if err != nil {
		return err
	}
	// Made with a length of zero so that no clubs is [] and not null.
	refs := make([]clubRefJSON, 0, len(clubs))
	for _, club := range clubs {
		refs = append(refs, clubRefJSON(club))
	}
	writeJSON(w, http.StatusOK, meJSON{
		ID: user.ID, Name: user.Name, TelegramUsername: orNull(user.TelegramUsername), Clubs: refs,
	})
	return nil
}

// cookie builds the session cookie. A negative maxAge deletes it.
func (s *server) cookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     sessionCookie,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.PublicURL.Scheme == "https",
	}
}

// orNull turns an empty string into JSON null.
func orNull(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
