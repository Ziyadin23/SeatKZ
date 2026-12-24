package httpapi_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ziyadin23/SeatKZ/internal/accounts"
	"github.com/Ziyadin23/SeatKZ/internal/booking"
	"github.com/Ziyadin23/SeatKZ/internal/clubs"
	"github.com/Ziyadin23/SeatKZ/internal/httpapi"
	"github.com/Ziyadin23/SeatKZ/internal/testdb"
)

// app is a running API on its own database.
type app struct {
	t         testing.TB
	ctx       context.Context
	pool      *pgxpool.Pool
	booking   *booking.Service
	handler   http.Handler
	url       string
	http      *http.Client
	organizer uuid.UUID
	club      uuid.UUID
}

func newApp(t testing.TB, change ...func(*httpapi.Options)) *app {
	t.Helper()
	pool := testdb.New(t)
	a := &app{t: t, ctx: context.Background(), pool: pool, booking: booking.New(pool)}

	options := httpapi.Options{
		Booking:  a.booking,
		Accounts: accounts.New(pool),
		Clubs:    clubs.New(pool),
		Ping:     pool.Ping,
		// Only errors, so that a failing test says what went wrong inside.
		Logger:    slog.New(slog.NewTextHandler(t.Output(), &slog.HandlerOptions{Level: slog.LevelError})),
		PublicURL: &url.URL{Scheme: "http", Host: "seatkz.test"},
		DevLogin:  true,
		Timezone:  "Asia/Almaty",
	}
	for _, f := range change {
		f(&options)
	}
	var err error
	if a.handler, err = httpapi.New(options); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(a.handler)
	t.Cleanup(server.Close)
	a.url = server.URL
	// Keep connections for reuse even when a thousand requests run at once.
	transport := &http.Transport{MaxIdleConnsPerHost: 1000}
	t.Cleanup(transport.CloseIdleConnections)
	a.http = &http.Client{Transport: transport, Timeout: time.Minute}

	organizer, err := accounts.New(pool).UpsertDevUser(a.ctx, "Organizer")
	if err != nil {
		t.Fatal(err)
	}
	a.organizer = organizer.ID
	a.scan(`INSERT INTO clubs (name, created_by) VALUES ('Chess Club', $1) RETURNING id`, a.organizer)(&a.club)
	a.exec(`INSERT INTO club_organizers (club_id, user_id) VALUES ($1, $2)`, a.club, a.organizer)
	return a
}

func (a *app) exec(sql string, args ...any) {
	a.t.Helper()
	if _, err := a.pool.Exec(a.ctx, sql, args...); err != nil {
		a.t.Fatalf("%s: %v", sql, err)
	}
}

func (a *app) scan(sql string, args ...any) func(...any) {
	a.t.Helper()
	return func(dest ...any) {
		a.t.Helper()
		if err := a.pool.QueryRow(a.ctx, sql, args...).Scan(dest...); err != nil {
			a.t.Fatalf("%s: %v", sql, err)
		}
	}
}

func (a *app) number(sql string, args ...any) int {
	a.t.Helper()
	var n int
	a.scan(sql, args...)(&n)
	return n
}

func (a *app) event(capacity int) uuid.UUID {
	a.t.Helper()
	id, err := a.booking.CreateEvent(a.ctx, booking.NewEvent{
		ClubID: a.club, CreatedBy: a.organizer, Title: "Blitz night", Location: "Room 101",
		StartsAt: time.Now().Add(24 * time.Hour), Capacity: capacity,
	})
	if err != nil {
		a.t.Fatalf("create event: %v", err)
	}
	return id
}

// response is an answer that has already been checked against openapi.yaml.
type response struct {
	status int
	header http.Header
	body   []byte
}

// send performs a request and checks the answer. It reports failures with Errorf,
// so it is safe to call from any goroutine.
func (a *app) send(req *http.Request) response {
	res, err := a.http.Do(req)
	if err != nil {
		a.t.Errorf("%s %s: %v", req.Method, req.URL.Path, err)
		return response{}
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		a.t.Errorf("%s %s: %v", req.Method, req.URL.Path, err)
	}
	if strings.HasPrefix(req.URL.Path, "/api/") {
		// Answers depend on who is asking and can carry a ticket, so nothing on
		// the way may keep a copy.
		if len(body) > 0 && res.Header.Get("Cache-Control") != "no-store" {
			a.t.Errorf("%s %s: Cache-Control %q", req.Method, req.URL.Path, res.Header.Get("Cache-Control"))
		}
		if err := conforms(req.Method, req.URL.Path, res.StatusCode, res.Header, body); err != nil {
			a.t.Errorf("%s %s answered %d %s\nagainst openapi.yaml: %v",
				req.Method, req.URL.Path, res.StatusCode, body, err)
		}
	}
	return response{res.StatusCode, res.Header, body}
}

func (a *app) request(method, path, body string) *http.Request {
	req, err := http.NewRequest(method, a.url+path, strings.NewReader(body))
	if err != nil {
		a.t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	return req
}

// student is someone with a session cookie, or a visitor without one.
type student struct {
	app    *app
	id     uuid.UUID
	cookie *http.Cookie
}

func (a *app) visitor() student { return student{app: a} }

// student logs in through the development login, like a browser would.
func (a *app) student(name string) student {
	res := a.send(a.request("POST", "/api/v1/auth/dev-login", `{"name":"`+name+`"}`))
	if res.status != http.StatusOK {
		a.t.Errorf("log in as %s: %d %s", name, res.status, res.body)
		return student{app: a}
	}
	var me struct {
		ID uuid.UUID `json:"id"`
	}
	decode(a.t, res, &me)
	return student{app: a, id: me.ID, cookie: sessionCookie(a.t, res)}
}

func (s student) request(method, path, body string) *http.Request {
	req := s.app.request(method, path, body)
	if s.cookie != nil {
		req.AddCookie(&http.Cookie{Name: s.cookie.Name, Value: s.cookie.Value})
	}
	return req
}

func (s student) do(method, path, body string) response {
	return s.app.send(s.request(method, path, body))
}

func sessionCookie(t testing.TB, res response) *http.Cookie {
	for _, c := range (&http.Response{Header: res.header}).Cookies() {
		if c.Name == "seatkz_session" {
			return c
		}
	}
	t.Error("no session cookie in the answer")
	return nil
}

func decode(t testing.TB, res response, into any) {
	if err := json.Unmarshal(res.body, into); err != nil {
		t.Errorf("decode %s: %v", res.body, err)
	}
}

// expect checks the status and, for errors, the code that clients switch on.
func expect(t testing.TB, what string, res response, status int, code string) {
	t.Helper()
	var e struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if len(res.body) > 0 {
		decode(t, res, &e)
	}
	if res.status != status || e.Error.Code != code {
		t.Errorf("%s: got %d %q, want %d %q (%s)", what, res.status, e.Error.Code, status, code, res.body)
	}
}

type registration struct {
	ID               uuid.UUID  `json:"id"`
	Status           string     `json:"status"`
	WaitlistPosition *int       `json:"waitlistPosition"`
	TicketCode       *uuid.UUID `json:"ticketCode"`
	RegisteredAt     string     `json:"registeredAt"`
}
