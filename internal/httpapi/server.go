// Package httpapi serves the REST API described in api/openapi.yaml.
//
// It decides who may do what and turns requests into calls on the other packages.
// Handlers return errors; writeError alone turns them into responses.
package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/Ziyadin23/SeatKZ/internal/accounts"
	"github.com/Ziyadin23/SeatKZ/internal/booking"
	"github.com/Ziyadin23/SeatKZ/internal/clubs"
)

// Options is everything the server needs.
type Options struct {
	Booking  *booking.Service
	Accounts *accounts.Service
	Clubs    *clubs.Service
	// Ping reports whether the database answers, for /readyz.
	Ping   func(context.Context) error
	Logger *slog.Logger

	// PublicURL is where the website is, and must be set. Cookies are Secure when
	// it is https.
	PublicURL     *url.URL
	DevLogin      bool
	TelegramLogin bool
	BotUsername   string
	Timezone      string
	// RequestTimeout is how long one request of the JSON API may take, and the
	// callback from Telegram. Zero means 10 seconds. It must be shorter than the
	// server's write timeout, so that the browser still gets the answer.
	RequestTimeout time.Duration

	// Telegram logs people in. It is nil when that isn't set up.
	Telegram *accounts.TelegramLogin
}

type server struct {
	Options
	// zone is Timezone, loaded once so that no request can fail on it.
	zone *time.Location
}

// New returns the handler for the whole API, including /healthz and /readyz.
func New(o Options) (http.Handler, error) {
	if o.RequestTimeout == 0 {
		o.RequestTimeout = 10 * time.Second
	}
	if o.PublicURL == nil {
		return nil, errors.New("the public URL is missing")
	}
	zone, err := time.LoadLocation(o.Timezone)
	if err != nil {
		return nil, fmt.Errorf("time zone: %w", err)
	}
	// What /config says follows from this, so the two can't disagree.
	o.TelegramLogin = o.Telegram != nil
	s := &server{Options: o, zone: zone}

	mux := http.NewServeMux()
	route := func(pattern string, h handlerFunc) {
		mux.Handle(pattern, s.limitTime(s.withSession(s.handle(h))))
	}
	// A change to a seat also keeps running when the browser goes away.
	seatRoute := func(pattern string, h handlerFunc) {
		mux.Handle(pattern, finishAnyway(s.limitTime(s.withSession(s.handle(h)))))
	}

	route("GET /api/v1/config", s.getConfig)
	route("POST /api/v1/auth/dev-login", s.devLogin)
	route("POST /api/v1/auth/logout", s.logout)
	route("GET /api/v1/me", loggedIn(s.getMe))
	route("PATCH /api/v1/me", loggedIn(s.updateMe))
	route("GET /api/v1/events/{eventId}", s.getEvent)
	seatRoute("POST /api/v1/events/{eventId}/registration", loggedIn(s.register))
	seatRoute("DELETE /api/v1/events/{eventId}/registration", loggedIn(s.cancelRegistration))
	route("GET /api/v1/me/registrations", loggedIn(s.listMyRegistrations))
	route("GET /api/v1/events", s.listEvents)

	route("POST /api/v1/clubs", loggedIn(s.createClub))
	route("GET /api/v1/clubs/{clubId}", loggedIn(s.getClub))
	route("POST /api/v1/clubs/{clubId}/organizers", loggedIn(s.addOrganizer))
	route("DELETE /api/v1/clubs/{clubId}/organizers/{userId}", loggedIn(s.removeOrganizer))
	route("GET /api/v1/clubs/{clubId}/events", loggedIn(s.listClubEvents))
	route("POST /api/v1/clubs/{clubId}/events", loggedIn(s.createEvent))
	// A higher limit gives seats away and calling off ends them, so these two are
	// changes to seats as well.
	seatRoute("PATCH /api/v1/events/{eventId}", loggedIn(s.updateEvent))
	seatRoute("POST /api/v1/events/{eventId}/cancel", loggedIn(s.cancelEvent))
	route("GET /api/v1/events/{eventId}/attendees", loggedIn(s.listAttendees))
	route("POST /api/v1/events/{eventId}/check-ins", loggedIn(s.checkIn))
	route("DELETE /api/v1/events/{eventId}/check-ins/{registrationId}", loggedIn(s.undoCheckIn))

	// A browser visits these two as pages, so they answer with redirects, not JSON.
	mux.HandleFunc("GET "+loginPath+"/login", s.startTelegramLogin)
	// The callback waits for Telegram and then writes to the database. One limit
	// covers both, and whoever it stops is asked to try again.
	mux.Handle("GET "+callbackPath, s.limitTime(http.HandlerFunc(s.finishTelegramLogin)))

	mux.HandleFunc("GET /healthz", s.healthz)
	mux.HandleFunc("GET /readyz", s.readyz)
	mux.Handle("/", s.handle(func(http.ResponseWriter, *http.Request) error { return errNotFound }))

	// SameSite=Lax cookies already stop most cross-site requests. This also refuses
	// those from other origins on the same site, such as a sibling subdomain.
	csrf := http.NewCrossOriginProtection()
	if err := csrf.AddTrustedOrigin(o.PublicURL.Scheme + "://" + o.PublicURL.Host); err != nil {
		return nil, fmt.Errorf("public URL: %w", err)
	}
	csrf.SetDenyHandler(s.handle(func(http.ResponseWriter, *http.Request) error { return errCrossOrigin }))

	// The outermost wrapper runs first.
	return s.observe(csrf.Handler(limitBody(mux))), nil
}

// healthz says that the process is up.
func (s *server) healthz(w http.ResponseWriter, r *http.Request) {
	fmt.Fprintln(w, "ok")
}

// readyz says that requests can be served, which needs the database.
func (s *server) readyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.Ping(ctx); err != nil {
		s.Logger.Warn("not ready", "error", err)
		http.Error(w, "database unavailable", http.StatusServiceUnavailable)
		return
	}
	fmt.Fprintln(w, "ok")
}
