package httpapi_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Ziyadin23/SeatKZ/internal/httpapi"
)

func TestConfig(t *testing.T) {
	t.Parallel()
	a := newApp(t, func(o *httpapi.Options) { o.BotUsername = "seatkz_bot" })
	res := a.visitor().do("GET", "/api/v1/config", "")
	want := `{"telegramLogin":false,"devLogin":true,"botUsername":"seatkz_bot","timezone":"Asia/Almaty","utcOffsetMinutes":300}`
	if res.status != 200 || strings.TrimSpace(string(res.body)) != want {
		t.Errorf("got %d %s", res.status, res.body)
	}

	// A zone that isn't a whole number of hours from UTC, and no bot.
	other := newApp(t, func(o *httpapi.Options) { o.Timezone = "Asia/Kolkata" })
	body := string(other.visitor().do("GET", "/api/v1/config", "").body)
	if !strings.Contains(body, `"botUsername":null`) || !strings.Contains(body, `"utcOffsetMinutes":330`) {
		t.Errorf("no bot, in India: %s", body)
	}
}

func TestLogInRenameAndLogOut(t *testing.T) {
	t.Parallel()
	a := newApp(t)

	res := a.visitor().do("POST", "/api/v1/auth/dev-login", `{"name":"  Aidana "}`)
	expect(t, "log in", res, 200, "")
	cookie := sessionCookie(t, res)
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" || cookie.Secure ||
		cookie.MaxAge != 30*24*60*60 {
		t.Errorf("cookie: %+v", cookie)
	}
	aidana := a.student("Aidana")
	if aidana.cookie.Value == cookie.Value {
		t.Error("two logins share one session")
	}

	// Only the hash of the cookie is stored.
	raw, err := base64.RawURLEncoding.DecodeString(cookie.Value)
	if err != nil || len(raw) != 32 {
		t.Fatalf("cookie value %q: %v", cookie.Value, err)
	}
	hash := sha256.Sum256(raw)
	if n := a.number(`SELECT count(*) FROM sessions WHERE token_hash = $1 AND expires_at > now() + interval '29 days'`, hash[:]); n != 1 {
		t.Errorf("%d sessions under the cookie's hash", n)
	}

	me := aidana.do("GET", "/api/v1/me", "")
	expect(t, "me", me, 200, "")
	if !strings.Contains(string(me.body), `"name":"Aidana","telegramUsername":null,"clubs":[]`) {
		t.Errorf("me: %s", me.body)
	}

	// The name can be changed, and logging in again keeps the change.
	expect(t, "rename", aidana.do("PATCH", "/api/v1/me", `{"name":"Aidana Serik"}`), 200, "")
	if again := a.student("Aidana"); again.id != aidana.id {
		t.Error("the same name logged in as somebody else")
	} else if res := again.do("GET", "/api/v1/me", ""); !strings.Contains(string(res.body), `"name":"Aidana Serik"`) {
		t.Errorf("after logging in again: %s", res.body)
	}

	// Clubs come by name.
	a.exec(`WITH c AS (INSERT INTO clubs (name, created_by) VALUES ('debate', $1), ('Art', $1) RETURNING id)
		INSERT INTO club_organizers (club_id, user_id) SELECT id, $1 FROM c`, aidana.id)
	res = aidana.do("GET", "/api/v1/me", "")
	if art, debate := strings.Index(string(res.body), "Art"), strings.Index(string(res.body), "debate"); art < 0 || debate < art {
		t.Errorf("clubs: %s", res.body)
	}

	out := aidana.do("POST", "/api/v1/auth/logout", "")
	expect(t, "log out", out, 204, "")
	if gone := sessionCookie(t, out); gone.MaxAge >= 0 || gone.Value != "" {
		t.Errorf("cookie after logout: %+v", gone)
	}
	expect(t, "me after logout", aidana.do("GET", "/api/v1/me", ""), 401, "unauthenticated")
	expect(t, "log out twice", aidana.do("POST", "/api/v1/auth/logout", ""), 204, "")
	expect(t, "log out as nobody", a.visitor().do("POST", "/api/v1/auth/logout", ""), 204, "")
}

func TestCookieIsSecureOnHTTPS(t *testing.T) {
	t.Parallel()
	a := newApp(t, func(o *httpapi.Options) { o.PublicURL = &url.URL{Scheme: "https", Host: "seatkz.kz"} })
	res := a.visitor().do("POST", "/api/v1/auth/dev-login", `{"name":"Dana"}`)
	if !sessionCookie(t, res).Secure {
		t.Error("cookie is not Secure")
	}
}

func TestSessionsThatDontCount(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	dana := a.student("Dana")
	a.exec(`UPDATE sessions SET expires_at = now() WHERE user_id = $1`, dana.id)
	expect(t, "expired", dana.do("GET", "/api/v1/me", ""), 401, "unauthenticated")

	for _, value := range []string{"", "nonsense", base64.RawURLEncoding.EncodeToString(make([]byte, 32))} {
		forged := student{app: a, cookie: &http.Cookie{Name: "seatkz_session", Value: value}}
		expect(t, "forged "+value, forged.do("GET", "/api/v1/me", ""), 401, "unauthenticated")
		// Pages that are open to everyone stay open.
		expect(t, "event", forged.do("GET", "/api/v1/events/"+a.event(1).String(), ""), 200, "")
	}
	expect(t, "visitor renames", a.visitor().do("PATCH", "/api/v1/me", `{"name":"x"}`), 401, "unauthenticated")
}

func TestDevLoginSwitchedOff(t *testing.T) {
	t.Parallel()
	a := newApp(t, func(o *httpapi.Options) { o.DevLogin = false })
	before := a.number(`SELECT count(*) FROM users`)
	res := a.visitor().do("POST", "/api/v1/auth/dev-login", `{"name":"Mallory"}`)
	expect(t, "dev login", res, 404, "not_found")
	if res.header.Get("Set-Cookie") != "" {
		t.Error("a cookie was set")
	}
	if after := a.number(`SELECT count(*) FROM users`); after != before {
		t.Error("a user was created")
	}
}

func TestBadRequests(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	dana := a.student("Dana")
	long := strings.Repeat("a", 101)

	for name, test := range map[string]struct {
		body   string
		status int
		code   string
	}{
		"not JSON":              {`{"name":`, 400, "invalid_request"},
		"nothing":               {``, 400, "invalid_request"},
		"an unknown field":      {`{"name":"Dana","admin":true}`, 400, "invalid_request"},
		"a wrong type":          {`{"name":7}`, 400, "invalid_request"},
		"two values":            {`{"name":"Dana"}{"name":"Aliya"}`, 400, "invalid_request"},
		"over 64 KB":            {`{"name":"` + strings.Repeat("a", 70_000) + `"}`, 400, "invalid_request"},
		"padded past 64 KB":     {`{"name":"Dana"}` + strings.Repeat(" ", 70_000), 400, "invalid_request"},
		"no name":               {`{}`, 422, "validation_failed"},
		"null":                  {`null`, 422, "validation_failed"},
		"only spaces":           {`{"name":"   "}`, 422, "validation_failed"},
		"too long":              {`{"name":"` + long + `"}`, 422, "validation_failed"},
		"a zero byte":           {`{"name":"a\u0000b"}`, 422, "validation_failed"},
		"100 letters, 200 byte": {`{"name":"` + strings.Repeat("ә", 100) + `"}`, 200, ""},
	} {
		for _, res := range []response{
			a.visitor().do("POST", "/api/v1/auth/dev-login", test.body),
			dana.do("PATCH", "/api/v1/me", test.body),
		} {
			expect(t, name, res, test.status, test.code)
			if test.status == 422 && !strings.Contains(string(res.body), `"fields":{"name":`) {
				t.Errorf("%s: no word about the name: %s", name, res.body)
			}
		}
	}
}

func TestUnknownAddresses(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	for _, request := range [][2]string{
		{"GET", "/api/v1/nothing"},
		{"GET", "/api/v1/events/" + uuid.NewString() + "/nothing"},
		{"PUT", "/api/v1/me"},
		{"GET", "/"},
	} {
		expect(t, request[0]+" "+request[1], a.visitor().do(request[0], request[1], ""), 404, "not_found")
	}
}

func TestRequestsFromOtherWebsitesAreRefused(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	dana := a.student("Dana")
	event := a.event(5)
	register := "/api/v1/events/" + event.String() + "/registration"
	from := func(origin, site string) *http.Request {
		req := dana.request("POST", register, "")
		req.Header.Set("Origin", origin)
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		return req
	}

	for name, req := range map[string]*http.Request{
		"another website":             from("https://evil.example", "cross-site"),
		"a sibling subdomain":         from("http://evil.seatkz.test", "same-site"),
		"a browser without Sec-Fetch": from("https://evil.example", ""),
	} {
		expect(t, name, a.send(req), 403, "forbidden")
	}
	if n := a.number(`SELECT count(*) FROM registrations`); n != 0 {
		t.Fatalf("%d registrations came from other websites", n)
	}
	// The website itself, which in development is on another port than the API.
	expect(t, "our website", a.send(from("http://seatkz.test", "same-site")), 201, "")
	// Reading is harmless and stays open.
	get := dana.request("GET", "/api/v1/events/"+event.String(), "")
	get.Header.Set("Sec-Fetch-Site", "cross-site")
	expect(t, "cross-site GET", a.send(get), 200, "")
}

func TestGetEvent(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	event := a.event(1)
	path := "/api/v1/events/" + event.String()
	dana, aliya := a.student("Dana"), a.student("Aliya")
	dana.do("POST", path+"/registration", "")
	aliya.do("POST", path+"/registration", "")

	res := a.visitor().do("GET", path, "")
	expect(t, "visitor", res, 200, "")
	for _, part := range []string{
		`"club":{"id":"` + a.club.String() + `","name":"Chess Club"}`, `"status":"upcoming"`,
		`"capacity":1,"confirmedCount":1,"waitlistCount":1,"myRegistration":null,"canManage":false`,
		`Z","status"`, // times are in UTC
	} {
		if !strings.Contains(string(res.body), part) {
			t.Errorf("visitor's view lacks %s: %s", part, res.body)
		}
	}
	res = aliya.do("GET", path, "")
	if !strings.Contains(string(res.body), `"status":"waitlisted","waitlistPosition":1,"ticketCode":null`) {
		t.Errorf("waiting student: %s", res.body)
	}
	res = a.student("Organizer").do("GET", path, "")
	if !strings.Contains(string(res.body), `"canManage":true`) {
		t.Errorf("organizer: %s", res.body)
	}

	expect(t, "unknown", a.visitor().do("GET", "/api/v1/events/"+uuid.NewString(), ""), 404, "event_not_found")
	expect(t, "not a UUID", a.visitor().do("GET", "/api/v1/events/blitz", ""), 404, "event_not_found")
}

func TestRegisterAndCancel(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	path := "/api/v1/events/" + a.event(1).String() + "/registration"
	dana, aliya := a.student("Dana"), a.student("Aliya")

	res := dana.do("POST", path, "")
	expect(t, "register", res, 201, "")
	var first, again, waiting registration
	decode(t, res, &first)
	if first.Status != "confirmed" || first.TicketCode == nil || first.WaitlistPosition != nil ||
		!strings.HasSuffix(first.RegisteredAt, "Z") {
		t.Errorf("first: %s", res.body)
	}
	res = dana.do("POST", path, "")
	expect(t, "repeat", res, 200, "")
	decode(t, res, &again)
	if again.ID != first.ID {
		t.Errorf("repeat gave another registration: %s", res.body)
	}
	res = aliya.do("POST", path, "")
	expect(t, "second student", res, 201, "")
	decode(t, res, &waiting)
	if waiting.Status != "waitlisted" || waiting.TicketCode != nil || waiting.WaitlistPosition == nil || *waiting.WaitlistPosition != 1 {
		t.Errorf("waiting: %s", res.body)
	}

	expect(t, "cancel", dana.do("DELETE", path, ""), 204, "")
	expect(t, "cancel again", dana.do("DELETE", path, ""), 404, "not_registered")

	expect(t, "visitor registers", a.visitor().do("POST", path, ""), 401, "unauthenticated")
	expect(t, "visitor cancels", a.visitor().do("DELETE", path, ""), 401, "unauthenticated")
	expect(t, "visitor, bad id", a.visitor().do("POST", "/api/v1/events/x/registration", ""), 401, "unauthenticated")
	for _, id := range []string{"x", uuid.NewString()} {
		missing := "/api/v1/events/" + id + "/registration"
		expect(t, "register "+id, dana.do("POST", missing, ""), 404, "event_not_found")
		expect(t, "cancel "+id, dana.do("DELETE", missing, ""), 404, "event_not_found")
	}

	started := a.event(3)
	a.exec(`UPDATE events SET starts_at = now() WHERE id = $1`, started)
	cancelled := a.event(3)
	if err := a.booking.CancelEvent(a.ctx, cancelled); err != nil {
		t.Fatal(err)
	}
	for code, id := range map[string]uuid.UUID{"event_started": started, "event_cancelled": cancelled} {
		path := "/api/v1/events/" + id.String() + "/registration"
		expect(t, "register, "+code, dana.do("POST", path, ""), 409, code)
		expect(t, "cancel, "+code, dana.do("DELETE", path, ""), 409, code)
	}

	used := a.event(3)
	path = "/api/v1/events/" + used.String() + "/registration"
	dana.do("POST", path, "")
	a.exec(`UPDATE registrations SET checked_in_at = now() WHERE event_id = $1`, used)
	expect(t, "cancel after check-in", dana.do("DELETE", path, ""), 409, "already_checked_in")
}

// hold locks an event's row, as another request in the middle of its work would.
func (a *app) hold(event uuid.UUID) (release func()) {
	a.t.Helper()
	tx, err := a.pool.Begin(a.ctx)
	if err != nil {
		a.t.Fatal(err)
	}
	a.t.Cleanup(func() { _ = tx.Rollback(a.ctx) })
	if _, err := tx.Exec(a.ctx, `SELECT 1 FROM events WHERE id = $1 FOR UPDATE`, event); err != nil {
		a.t.Fatal(err)
	}
	return func() {
		a.t.Helper()
		if err := tx.Rollback(a.ctx); err != nil {
			a.t.Fatal(err)
		}
	}
}

// eventually waits for something that another goroutine is about to do.
func eventually(t testing.TB, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited in vain until %s", what)
		}
	}
}

func TestTooLongAWaitAnswersBusy(t *testing.T) {
	t.Parallel()
	a := newApp(t, func(o *httpapi.Options) { o.RequestTimeout = 300 * time.Millisecond })
	event := a.event(5)
	dana := a.student("Dana")
	path := "/api/v1/events/" + event.String() + "/registration"
	a.hold(event)

	for _, method := range []string{"POST", "DELETE"} {
		res := dana.do(method, path, "")
		expect(t, method, res, 503, "busy")
		if res.header.Get("Retry-After") == "" {
			t.Errorf("%s: no Retry-After", method)
		}
	}
	if n := a.number(`SELECT count(*) FROM registrations`); n != 0 {
		t.Errorf("busy, yet %d registrations", n)
	}
}

// A database that doesn't answer must not keep a request, and with it a
// connection, for ever.
func TestAStuckDatabaseAnswersBusy(t *testing.T) {
	t.Parallel()
	a := newApp(t, func(o *httpapi.Options) { o.RequestTimeout = 300 * time.Millisecond })
	dana := a.student("Dana")
	a.holdRow(`LOCK TABLE sessions`)
	a.http.Timeout = 10 * time.Second

	expect(t, "who am I", dana.do("GET", "/api/v1/me", ""), 503, "busy")
}

// A student presses Register and closes the tab while the request is waiting.
func TestRegistrationFinishesAfterTheBrowserIsGone(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	event := a.event(5)
	dana := a.student("Dana")

	// A second server around the same handler, to see when it notices the hang-up.
	hungUp := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		context.AfterFunc(r.Context(), func() { close(hungUp) })
		a.handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)

	release := a.hold(event)
	ctx, closeTab := context.WithCancel(a.ctx)
	req := dana.request("POST", "/api/v1/events/"+event.String()+"/registration", "").Clone(ctx)
	var err error
	if req.URL, err = url.Parse(server.URL + req.URL.Path); err != nil {
		t.Fatal(err)
	}
	req.Host = ""
	failed := make(chan error, 1)
	go func() {
		_, err := a.http.Do(req)
		failed <- err
	}()

	eventually(t, "the request waits for the lock", func() bool {
		return a.number(`SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`) == 1
	})
	closeTab()
	if err := <-failed; !errors.Is(err, context.Canceled) {
		t.Fatalf("the client saw %v", err)
	}
	select {
	case <-hungUp:
	case <-time.After(5 * time.Second):
		t.Fatal("the server didn't notice")
	}
	release()

	eventually(t, "the seat is there", func() bool {
		return a.number(`SELECT count(*) FROM registrations WHERE user_id = $1 AND status = 'confirmed'`, dana.id) == 1
	})
}

func TestHealth(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	expectStatus := func(a *app, path string, status int) {
		t.Helper()
		if res := a.send(a.request("GET", path, "")); res.status != status {
			t.Errorf("%s: %d %s, want %d", path, res.status, res.body, status)
		}
	}
	expectStatus(a, "/healthz", 200)
	expectStatus(a, "/readyz", 200)

	down := newApp(t, func(o *httpapi.Options) {
		o.Ping = func(context.Context) error { return errors.New("connection refused") }
	})
	expectStatus(down, "/healthz", 200)
	expectStatus(down, "/readyz", 503)
}
