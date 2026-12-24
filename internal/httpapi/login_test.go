package httpapi_test

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/coreos/go-oidc/v3/oidc/oidctest"

	"github.com/Ziyadin23/SeatKZ/internal/accounts"
	"github.com/Ziyadin23/SeatKZ/internal/httpapi"
)

const (
	clientID     = "424242"
	clientSecret = "Client-Secret_nobody-may-see"
)

var rsaKeys = sync.OnceValue(func() (keys [2]*rsa.PrivateKey) {
	for i := range keys {
		var err error
		if keys[i], err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
			panic(err)
		}
	}
	return keys
})

var ecKey = sync.OnceValue(func() *ecdsa.PrivateKey {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	return key
})

// loginServer plays oauth.telegram.org: discovery and keys come from oidctest, and
// the token endpoint is here, as strict as the real one.
type loginServer struct {
	t   *testing.T
	url string

	down        atomic.Bool
	hang        atomic.Bool
	discoveries atomic.Int32

	mu      sync.Mutex
	codes   map[string]grant // the unused codes
	secrets []string         // everything that must stay out of the log
}

// grant is what a code was issued for.
type grant struct {
	challenge, redirectURI string
	answer                 map[string]any
}

func newLoginServer(t *testing.T) *loginServer {
	t.Helper()
	basic := base64.StdEncoding.EncodeToString([]byte(clientID + ":" + clientSecret))
	s := &loginServer{t: t, codes: map[string]grant{}, secrets: []string{clientSecret, basic}}
	keys := &oidctest.Server{
		PublicKeys: []oidctest.PublicKey{
			{PublicKey: rsaKeys()[0].Public(), KeyID: "rsa", Algorithm: oidc.RS256},
			{PublicKey: ecKey().Public(), KeyID: "ec", Algorithm: oidc.ES256},
		},
		Algorithms: []string{oidc.RS256, oidc.ES256},
	}
	done := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.down.Load() {
			http.Error(w, "down for a moment", http.StatusServiceUnavailable)
			return
		}
		if r.URL.Path == "/.well-known/openid-configuration" {
			s.discoveries.Add(1)
		}
		if r.URL.Path != "/token" {
			keys.ServeHTTP(w, r)
			return
		}
		if s.hang.Load() {
			<-done
			return
		}
		s.token(w, r)
	}))
	// Cleanups run last first: the waiting handlers are released, then the server closes.
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(done) })
	s.url = server.URL
	keys.SetIssuer(server.URL)
	return s
}

func (s *loginServer) token(w http.ResponseWriter, r *http.Request) {
	refuse := func(why string) {
		s.t.Logf("token endpoint refuses: %s", why)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		// A careless server quotes the request back.
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error":             "invalid_grant",
			"error_description": "bad " + r.PostFormValue("code") + " " + r.Header.Get("Authorization"),
		})
	}
	id, secret, ok := r.BasicAuth()
	if !ok || id != clientID || secret != clientSecret || r.PostFormValue("client_secret") != "" {
		refuse("client_secret_basic expected")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	code := r.PostFormValue("code")
	issued, ok := s.codes[code]
	delete(s.codes, code) // a code works once
	verifier := r.PostFormValue("code_verifier")
	sum := sha256.Sum256([]byte(verifier))
	switch {
	case !ok:
		refuse("unknown code")
	case r.PostFormValue("grant_type") != "authorization_code" || r.PostFormValue("client_id") != clientID:
		refuse("wrong grant type or client id")
	case r.PostFormValue("redirect_uri") != issued.redirectURI:
		refuse("wrong redirect URI")
	case verifier == "" || base64.RawURLEncoding.EncodeToString(sum[:]) != issued.challenge:
		refuse("the PKCE verifier doesn't match the challenge")
	default:
		s.secrets = append(s.secrets, verifier)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(issued.answer)
	}
}

// person says yes at Telegram. change may spoil any claim of the ID token.
type person struct {
	id             int64
	name, username string
	change         func(claims map[string]any)
	sign           func(claims string) string
}

var aidana = person{id: 987654321, name: "Aidana", username: "aidana"}

func signRS256(claims string) string {
	return oidctest.SignIDToken(rsaKeys()[0], "rsa", oidc.RS256, claims)
}

// approve is Telegram's page: it reads the request and returns a code for it.
func (s *loginServer) approve(request url.Values, who person) string {
	s.t.Helper()
	claims := map[string]any{
		"iss": s.url, "aud": clientID, "sub": "1234123412341234123",
		"iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
		"id": who.id, "name": who.name, "preferred_username": who.username,
		"nonce": request.Get("nonce"),
	}
	if who.change != nil {
		who.change(claims)
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		s.t.Fatal(err)
	}
	sign := who.sign
	if sign == nil {
		sign = signRS256
	}
	idToken := sign(string(payload))
	code, access := "code-"+rand.Text(), "access-"+rand.Text()

	s.mu.Lock()
	defer s.mu.Unlock()
	s.codes[code] = grant{
		challenge:   request.Get("code_challenge"),
		redirectURI: request.Get("redirect_uri"),
		answer:      map[string]any{"access_token": access, "token_type": "Bearer", "expires_in": 3600, "id_token": idToken},
	}
	s.secrets = append(s.secrets, code, access, idToken)
	return code
}

type capturedLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *capturedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *capturedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

type loginApp struct {
	*app
	telegram *loginServer
	logs     *capturedLog
}

// newLoginApp is the API with Telegram login switched on against a fake.
func newLoginApp(t *testing.T, change ...func(*httpapi.Options)) *loginApp {
	t.Helper()
	l := &loginApp{telegram: newLoginServer(t), logs: &capturedLog{}}
	logger := slog.New(slog.NewTextHandler(l.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	l.app = newApp(t, append([]func(*httpapi.Options){func(o *httpapi.Options) {
		o.Logger = logger
		o.Telegram = accounts.NewTelegramLogin(accounts.TelegramConfig{
			Issuer: l.telegram.url, ClientID: clientID, ClientSecret: clientSecret, Logger: logger,
		})
	}}, change...)...)
	// The redirects are what is being tested.
	l.http.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	// Whatever a test does, none of this may ever reach the log.
	t.Cleanup(func() {
		l.telegram.mu.Lock()
		defer l.telegram.mu.Unlock()
		for _, secret := range l.telegram.secrets {
			if strings.Contains(l.logs.String(), secret) {
				t.Errorf("the log contains %q:\n%s", secret, l.logs)
			}
		}
	})
	return l
}

func (l *loginApp) keepSecret(secret string) {
	l.telegram.mu.Lock()
	defer l.telegram.mu.Unlock()
	l.telegram.secrets = append(l.telegram.secrets, secret)
}

func cookieNamed(res response, name string) *http.Cookie {
	for _, c := range (&http.Response{Header: res.header}).Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// attempt is a browser that has been sent to Telegram.
type attempt struct {
	app     *loginApp
	cookie  *http.Cookie
	request url.Values // what Telegram was asked
}

// startLogin follows the "Log in with Telegram" link.
func (l *loginApp) startLogin(returnTo string) attempt {
	l.t.Helper()
	res := l.send(l.request("GET", "/api/v1/auth/telegram/login?returnTo="+url.QueryEscape(returnTo), ""))
	location, err := url.Parse(res.header.Get("Location"))
	if res.status != http.StatusFound || err != nil || !strings.HasPrefix(location.String(), l.telegram.url+"/auth?") {
		l.t.Fatalf("login answered %d to %q\n%s", res.status, res.header.Get("Location"), l.logs)
	}
	a := attempt{app: l, cookie: cookieNamed(res, "seatkz_login"), request: location.Query()}
	if a.cookie == nil {
		l.t.Fatal("no login cookie")
	}
	l.keepSecret(a.cookie.Value)
	return a
}

// callback is Telegram sending the browser back with these parameters.
func (a attempt) callback(query url.Values) response {
	req := a.app.request("GET", "/api/v1/auth/telegram/callback?"+query.Encode(), "")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	if a.cookie != nil {
		req.AddCookie(&http.Cookie{Name: a.cookie.Name, Value: a.cookie.Value})
	}
	return a.app.send(req)
}

// comeBack is the whole return journey of a person who said yes.
func (a attempt) comeBack(who person) response {
	a.app.t.Helper()
	code := a.app.telegram.approve(a.request, who)
	return a.callback(url.Values{"code": {code}, "state": {a.request.Get("state")}})
}

// loggedInAs checks that the answer started a session and returns who /me says it is.
func (l *loginApp) loggedInAs(res response) (me struct {
	ID               string
	Name             string
	TelegramUsername string
}) {
	l.t.Helper()
	session := cookieNamed(res, "seatkz_session")
	if session == nil {
		l.t.Fatalf("no session: %d %q\n%s", res.status, res.header.Get("Location"), l.logs)
	}
	l.keepSecret(session.Value)
	got := student{app: l.app, cookie: session}.do("GET", "/api/v1/me", "")
	expect(l.t, "me", got, 200, "")
	decode(l.t, got, &me)
	return me
}

// What the login page is told about somebody who was on their way to /tickets.
const toTickets = "&returnTo=%2Ftickets"

// refused checks that the browser was sent to the login page and nobody got in.
// query is what follows "error=".
func (l *loginApp) refused(what string, res response, query string) {
	l.t.Helper()
	want := "http://seatkz.test/login?error=" + query
	if res.status != http.StatusFound || res.header.Get("Location") != want {
		l.t.Errorf("%s: %d %q, want %s\n%s", what, res.status, res.header.Get("Location"), want, l.logs)
	}
	if cookieNamed(res, "seatkz_session") != nil {
		l.t.Errorf("%s: a session cookie was set", what)
	}
}

func TestLogInWithTelegram(t *testing.T) {
	t.Parallel()
	l := newLoginApp(t)
	l.exec(`DELETE FROM club_organizers`)

	first := l.startLogin("/events/6f1c2a9e-0b7d-4c1e-9a53-2d8f4b6e7a10")
	asked := first.request
	if asked.Get("client_id") != clientID || asked.Get("response_type") != "code" ||
		asked.Get("redirect_uri") != "http://seatkz.test/api/v1/auth/telegram/callback" ||
		asked.Get("scope") != "openid profile telegram:bot_access" ||
		asked.Get("code_challenge_method") != "S256" || len(asked.Get("code_challenge")) != 43 ||
		len(asked.Get("state")) < 20 || len(asked.Get("nonce")) < 20 || asked.Get("client_secret") != "" {
		t.Errorf("asked Telegram %v", asked)
	}
	// The fake refuses a token request without the right verifier, secret and
	// redirect URI, so getting in proves they were sent.
	res := first.comeBack(aidana)
	if res.status != http.StatusFound ||
		res.header.Get("Location") != "http://seatkz.test/events/6f1c2a9e-0b7d-4c1e-9a53-2d8f4b6e7a10" {
		t.Fatalf("%d %q\n%s", res.status, res.header.Get("Location"), l.logs)
	}
	me := l.loggedInAs(res)
	if me.Name != "Aidana" || me.TelegramUsername != "aidana" {
		t.Errorf("me: %+v", me)
	}
	if n := l.number(`SELECT count(*) FROM users WHERE telegram_id = 987654321`); n != 1 {
		t.Errorf("%d users with the Telegram id", n)
	}
	if spent := cookieNamed(res, "seatkz_login"); spent == nil || spent.MaxAge >= 0 || spent.Value != "" {
		t.Errorf("the login cookie stays: %+v", spent)
	}

	// Coming back: the name chosen here is kept, the username follows Telegram.
	session := cookieNamed(res, "seatkz_session")
	expect(t, "rename", student{app: l.app, cookie: session}.do("PATCH", "/api/v1/me", `{"name":"Aidana Serik"}`), 200, "")
	again := l.startLogin("").comeBack(person{id: aidana.id, name: "Aika", username: "aika_new"})
	if got := again.header.Get("Location"); got != "http://seatkz.test/" {
		t.Errorf("returned to %q", got)
	}
	back := l.loggedInAs(again)
	if back.ID != me.ID || back.Name != "Aidana Serik" || back.TelegramUsername != "aika_new" {
		t.Errorf("came back as %+v, was %+v", back, me)
	}
	if first.request.Get("state") == l.startLogin("").request.Get("state") {
		t.Error("two attempts share a state")
	}
	if n := l.telegram.discoveries.Load(); n != 1 {
		t.Errorf("discovered %d times", n)
	}
}

func TestWhatTelegramMayAlsoSend(t *testing.T) {
	t.Parallel()
	l := newLoginApp(t)
	without := func(claim string) func(map[string]any) {
		return func(claims map[string]any) { delete(claims, claim) }
	}
	for what, who := range map[string]person{
		"ES256": {id: 11, name: "Dana", sign: func(claims string) string {
			return oidctest.SignIDToken(ecKey(), "ec", oidc.ES256, claims)
		}},
		"no nonce":    {id: 12, name: "Dana", change: without("nonce")},
		"no nonce 2":  {id: 13, name: "Dana", change: without("nonce")},
		"no username": {id: 14, name: "Dana", change: without("preferred_username")},
		"no name":     {id: 15, change: without("name")},
	} {
		me := l.loggedInAs(l.startLogin("/").comeBack(who))
		if me.ID == "" || me.Name == "" {
			t.Errorf("%s: %+v", what, me)
		}
	}
	// Said once, however many tokens come without one.
	if n := strings.Count(l.logs.String(), "carries no nonce"); n != 1 {
		t.Errorf("the missing nonce was logged %d times", n)
	}
}

func TestLoginsThatAreRefused(t *testing.T) {
	t.Parallel()
	l := newLoginApp(t)
	users := l.number(`SELECT count(*) FROM users`)

	set := func(claim string, value any) person {
		who := aidana
		who.change = func(claims map[string]any) { claims[claim] = value }
		return who
	}
	drop := func(claim string) person {
		who := aidana
		who.change = func(claims map[string]any) { delete(claims, claim) }
		return who
	}
	wrongSignature := aidana
	wrongSignature.sign = func(claims string) string {
		return oidctest.SignIDToken(rsaKeys()[1], "rsa", oidc.RS256, claims)
	}
	symmetric := aidana
	symmetric.sign = func(claims string) string {
		return oidctest.SignIDToken([]byte(strings.Repeat(clientSecret, 2)), "rsa", "HS256", claims)
	}

	// What Telegram signed is not good enough.
	for what, who := range map[string]person{
		"another audience":  set("aud", "999999"),
		"another issuer":    set("iss", "https://oauth.telegram.org"),
		"expired":           set("exp", time.Now().Add(-time.Minute).Unix()),
		"no expiry":         drop("exp"),
		"wrong signature":   wrongSignature,
		"signed with HS256": symmetric,
		"wrong nonce":       set("nonce", "from-another-attempt"),
		"no id":             drop("id"),
		"id zero":           set("id", 0),
		"negative id":       set("id", -5),
		"id as text":        set("id", "987654321"),
		"fractional id":     set("id", 1.5),
	} {
		l.refused(what, l.startLogin("/tickets").comeBack(who), "failed"+toTickets)
	}

	// What came back to the callback is not good enough.
	for what, test := range map[string]struct {
		query func(state string) url.Values
		code  string
	}{
		"wrong state":  {func(string) url.Values { return url.Values{"code": {"x"}, "state": {"guess"}} }, "expired"},
		"no state":     {func(string) url.Values { return url.Values{"code": {"x"}} }, "expired"},
		"denied":       {func(s string) url.Values { return url.Values{"error": {"access_denied"}, "state": {s}} }, "denied"},
		"other error":  {func(s string) url.Values { return url.Values{"error": {"server_error"}, "state": {s}} }, "failed"},
		"no code":      {func(s string) url.Values { return url.Values{"state": {s}} }, "failed"},
		"unknown code": {func(s string) url.Values { return url.Values{"code": {"code-made-up"}, "state": {s}} }, "failed"},
	} {
		a := l.startLogin("/tickets")
		l.keepSecret("code-made-up")
		l.refused(what, a.callback(test.query(a.request.Get("state"))), test.code+toTickets)
	}

	// The browser doesn't have the cookie, or has a different one.
	a := l.startLogin("/")
	code := l.telegram.approve(a.request, aidana)
	query := url.Values{"code": {code}, "state": {a.request.Get("state")}}
	for what, cookie := range map[string]*http.Cookie{
		"no cookie":          nil,
		"nonsense":           {Name: "seatkz_login", Value: "nonsense"},
		"empty attempt":      {Name: "seatkz_login", Value: base64.RawURLEncoding.EncodeToString([]byte(`{}`))},
		"another attempt's":  l.startLogin("/").cookie,
		"the session cookie": {Name: "seatkz_session", Value: a.cookie.Value},
	} {
		res := attempt{app: l, cookie: cookie}.callback(query)
		l.refused(what, res, "expired")
		// Somebody else's cookie is none of this request's business.
		if cookieNamed(res, "seatkz_login") != nil {
			t.Errorf("%s: the login cookie was touched", what)
		}
	}

	// A cookie without secrets doesn't match an answer without a state.
	empty := &http.Cookie{Name: "seatkz_login", Value: base64.RawURLEncoding.EncodeToString([]byte(`{}`))}
	l.refused("empty attempt, no state",
		attempt{app: l, cookie: empty}.callback(url.Values{"code": {code}}), "expired")

	if after := l.number(`SELECT count(*) FROM users`); after != users {
		t.Errorf("%d users were created", after-users)
	}
	if n := l.number(`SELECT count(*) FROM sessions`); n != 0 {
		t.Errorf("%d sessions were created", n)
	}
	// The reasons are in the log for whoever runs the server.
	for _, reason := range []string{"expected audience", "token is expired", "wrong nonce", "no usable Telegram id", "invalid_grant"} {
		if !strings.Contains(l.logs.String(), reason) {
			t.Errorf("the log doesn't mention %q", reason)
		}
	}
}

func TestALoginCookieWorksOnce(t *testing.T) {
	t.Parallel()
	l := newLoginApp(t)
	a := l.startLogin("/")
	query := url.Values{"code": {l.telegram.approve(a.request, aidana)}, "state": {a.request.Get("state")}}
	res := a.callback(query)
	l.loggedInAs(res)

	// The browser drops the cookie as told, so a reload has none.
	if spent := cookieNamed(res, "seatkz_login"); spent == nil || spent.MaxAge >= 0 || spent.Path != "/api/v1/auth/telegram" {
		t.Fatalf("the cookie isn't deleted: %+v", spent)
	}
	l.refused("reload", attempt{app: l}.callback(query), "expired")
	// Somebody who kept a copy gets nowhere either: Telegram takes a code once.
	l.refused("replay", a.callback(query), "failed")
	if n := l.number(`SELECT count(*) FROM sessions`); n != 1 {
		t.Errorf("%d sessions", n)
	}
}

func TestReturnToStaysOnThisSite(t *testing.T) {
	t.Parallel()
	l := newLoginApp(t)
	returnedTo := func(returnTo string) string {
		return l.startLogin(returnTo).comeBack(aidana).header.Get("Location")
	}

	// Without a slash in front, what follows our address could name another host.
	// Control characters have no place in a header. Both end on the front page.
	for _, returnTo := range []string{
		"", "events", "evil.example", "@evil.example", ".evil.example", ":443@evil.example", " /events",
		`\/evil.example`, `\\evil.example`,
		"https://evil.example", "http:/evil.example", "HTTPS:evil.example", "javascript:alert(1)", "data:text/html,x",
		"%2F%2Fevil.example", "%2Fevents", "https%3A%2F%2Fevil.example",
		"/\t/evil.example", "/\n/evil.example", "/\r\nSet-Cookie: a=b", "/events\x00", "/\x7f", "/\u0085",
		"/" + strings.Repeat("a", 600),
	} {
		if got := returnedTo(returnTo); got != "http://seatkz.test/" {
			t.Errorf("returnTo %q led to %q", returnTo, got)
		}
	}
	// With the slash, it is a path on this site, however much it looks like another
	// address: the host ended at that first slash.
	for returnTo, want := range map[string]string{
		"/":                                  "/",
		"/tickets":                           "/tickets",
		"/organize/clubs/6f1c2a9e/new-event": "/organize/clubs/6f1c2a9e/new-event",
		"/events?a=1&b=2#top":                "/events?a=1&b=2#top",
		"/?q=ш":                              "/?q=%d1%88",
		"//evil.example":                     "//evil.example",
		"///evil.example/events":             "///evil.example/events",
		`/\evil.example`:                     `/\evil.example`,
		"/..//evil.example":                  "/..//evil.example",
		"/%2F%2Fevil.example":                "/%2F%2Fevil.example",
		"/%252F%252Fevil.example":            "/%252F%252Fevil.example",
		"/%5C%5cevil.example":                "/%5C%5cevil.example",
		"/%09/evil.example":                  "/%09/evil.example",
		"/%0d%0aSet-Cookie:%20a=b":           "/%0d%0aSet-Cookie:%20a=b",
		"/\u2028/evil.example":               "/%e2%80%a8/evil.example",
	} {
		if got := returnedTo(returnTo); got != "http://seatkz.test"+want {
			t.Errorf("returnTo %q led to %q, want %q", returnTo, got, want)
		}
	}
}

func TestASecondTryStillEndsWhereThePersonWasGoing(t *testing.T) {
	t.Parallel()
	l := newLoginApp(t)

	// However a login fails, the login page learns where the person was going.
	const returnTo = "/events/6f1c2a9e?from=list&tab=2"
	a := l.startLogin(returnTo)
	res := a.callback(url.Values{"error": {"access_denied"}, "state": {a.request.Get("state")}})
	l.refused("denied", res, "denied&returnTo=%2Fevents%2F6f1c2a9e%3Ffrom%3Dlist%26tab%3D2")
	page, err := url.Parse(res.header.Get("Location"))
	if err != nil || page.Query().Get("returnTo") != returnTo {
		t.Errorf("the page reads %q", page.Query().Get("returnTo"))
	}
	a = l.startLogin("/tickets")
	l.refused("expired", a.callback(url.Values{"code": {"x"}, "state": {"guess"}}), "expired"+toTickets)

	// Never a way off this site, whether it was hostile from the start...
	down := newLoginApp(t)
	down.telegram.down.Store(true)
	for _, hostile := range []string{"@evil.example", "https://evil.example", `\\evil.example`, "%2F%2Fevil.example"} {
		a := l.startLogin(hostile)
		l.refused(hostile, a.callback(url.Values{"error": {"access_denied"}, "state": {a.request.Get("state")}}), "denied")
		res := down.visitor().do("GET", "/api/v1/auth/telegram/login?returnTo="+url.QueryEscape(hostile), "")
		down.refused(hostile+" while down", res, "unavailable")
	}
	// ...or was written into the cookie afterwards.
	forged := attempt{app: l, cookie: &http.Cookie{Name: "seatkz_login", Value: base64.RawURLEncoding.EncodeToString(
		[]byte(`{"State":"s","Nonce":"n","Verifier":"v","ReturnTo":"@evil.example"}`))}}
	l.refused("forged cookie", forged.callback(url.Values{"error": {"access_denied"}, "state": {"s"}}), "denied")

	a = l.startLogin("/")
	a.cookie = rewriteReturnTo(t, a.cookie, "@evil.example")
	if got := a.comeBack(aidana).header.Get("Location"); got != "http://seatkz.test/" {
		t.Errorf("a successful login with a forged cookie led to %q", got)
	}
}

// rewriteReturnTo is somebody editing their own login cookie.
func rewriteReturnTo(t *testing.T, c *http.Cookie, returnTo string) *http.Cookie {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		t.Fatal(err)
	}
	var login map[string]string
	if err := json.Unmarshal(raw, &login); err != nil {
		t.Fatal(err)
	}
	login["ReturnTo"] = returnTo
	if raw, err = json.Marshal(login); err != nil {
		t.Fatal(err)
	}
	return &http.Cookie{Name: c.Name, Value: base64.RawURLEncoding.EncodeToString(raw)}
}

func TestLoginCookies(t *testing.T) {
	t.Parallel()
	for scheme, secure := range map[string]bool{"http": false, "https": true} {
		l := newLoginApp(t, func(o *httpapi.Options) { o.PublicURL = &url.URL{Scheme: scheme, Host: "seatkz.test"} })
		a := l.startLogin("/")
		check := func(what string, c *http.Cookie, path string, maxAge int) {
			t.Helper()
			if c == nil || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Secure != secure ||
				c.Path != path || c.MaxAge != maxAge || c.Domain != "" {
				t.Errorf("%s over %s: %+v", what, scheme, c)
			}
		}
		check("login", a.cookie, "/api/v1/auth/telegram", 600)
		if got := a.request.Get("redirect_uri"); got != scheme+"://seatkz.test/api/v1/auth/telegram/callback" {
			t.Errorf("redirect URI %q", got)
		}
		res := a.comeBack(aidana)
		check("session", cookieNamed(res, "seatkz_session"), "/", 30*24*60*60)
		check("deleted login", cookieNamed(res, "seatkz_login"), "/api/v1/auth/telegram", -1)
		if got := res.header.Get("Location"); got != scheme+"://seatkz.test/" {
			t.Errorf("returned to %q", got)
		}
		if res.header.Get("Cache-Control") != "no-store" {
			t.Errorf("Cache-Control %q", res.header.Get("Cache-Control"))
		}
	}
}

func TestTelegramIsDownAtFirst(t *testing.T) {
	t.Parallel()
	l := newLoginApp(t)
	l.telegram.down.Store(true)

	config := l.visitor().do("GET", "/api/v1/config", "")
	if !strings.Contains(string(config.body), `"telegramLogin":true`) {
		t.Errorf("config: %s", config.body)
	}
	res := l.visitor().do("GET", "/api/v1/auth/telegram/login?returnTo=/tickets", "")
	l.refused("while down", res, "unavailable"+toTickets)
	if cookieNamed(res, "seatkz_login") != nil {
		t.Error("a login cookie was set")
	}

	l.telegram.down.Store(false)
	l.loggedInAs(l.startLogin("/").comeBack(aidana))

	// It goes down again between the two halves of a login.
	a := l.startLogin("/")
	code := l.telegram.approve(a.request, aidana)
	l.telegram.down.Store(true)
	l.refused("down on the way back", a.callback(url.Values{"code": {code}, "state": {a.request.Get("state")}}), "failed")
	if n := l.telegram.discoveries.Load(); n != 1 {
		t.Errorf("discovered %d times after succeeding once", n)
	}
}

func TestASilentTelegramIsNotWaitedForForever(t *testing.T) {
	t.Parallel()
	// Discovery goes to this fake as usual; only its token endpoint falls silent.
	silent := newLoginServer(t)
	l := newLoginApp(t, func(o *httpapi.Options) {
		o.Telegram = accounts.NewTelegramLogin(accounts.TelegramConfig{
			Issuer: silent.url, ClientID: clientID, ClientSecret: clientSecret,
			Logger: o.Logger, Timeout: 200 * time.Millisecond,
		})
	})
	l.telegram = silent
	a := l.startLogin("/")
	code := l.telegram.approve(a.request, aidana)
	l.telegram.hang.Store(true)

	start := time.Now()
	l.refused("silent", a.callback(url.Values{"code": {code}, "state": {a.request.Get("state")}}), "failed")
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("waited %v", took)
	}
}

func TestAHangingDatabaseDoesNotHoldALogin(t *testing.T) {
	t.Parallel()
	for _, table := range []string{"users", "sessions"} {
		l := newLoginApp(t, func(o *httpapi.Options) { o.RequestTimeout = 500 * time.Millisecond })
		a := l.startLogin("/tickets")
		// Writes to the table wait from here on.
		release := l.holdRow(`LOCK TABLE ` + table + ` IN EXCLUSIVE MODE`)

		start := time.Now()
		l.refused(table, a.comeBack(aidana), "failed"+toTickets)
		// The database's own limit would be ten seconds, and there is none while
		// waiting for a free connection or for a network that has gone quiet.
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("%s: waited %v", table, took)
		}
		// Only the lock's holder still has a connection.
		eventually(t, "the login's connection is free again", func() bool {
			return l.pool.Stat().AcquiredConns() == 1
		})
		release()
	}
}

func TestTelegramLoginSwitchedOff(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.http.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	for path, query := range map[string]string{
		"/api/v1/auth/telegram/login":                        "unavailable",
		"/api/v1/auth/telegram/login?returnTo=/tickets":      "unavailable" + toTickets,
		"/api/v1/auth/telegram/login?returnTo=@evil.example": "unavailable",
		"/api/v1/auth/telegram/callback?code=x&state=y":      "unavailable",
	} {
		res := a.visitor().do("GET", path, "")
		if res.status != http.StatusFound || res.header.Get("Location") != "http://seatkz.test/login?error="+query ||
			len(res.header.Values("Set-Cookie")) != 0 {
			t.Errorf("%s: %d %v", path, res.status, res.header)
		}
	}
	// The cookie has been in the browser's hands, so where it says to go is checked
	// here too.
	req := a.request("GET", "/api/v1/auth/telegram/callback", "")
	req.AddCookie(&http.Cookie{Name: "seatkz_login", Value: base64.RawURLEncoding.EncodeToString(
		[]byte(`{"State":"s","Nonce":"n","Verifier":"v","ReturnTo":"@evil.example"}`))})
	if got := a.send(req).header.Get("Location"); got != "http://seatkz.test/login?error=unavailable" {
		t.Errorf("forged cookie led to %q", got)
	}
	if res := a.visitor().do("GET", "/api/v1/config", ""); !strings.Contains(string(res.body), `"telegramLogin":false`) {
		t.Errorf("config: %s", res.body)
	}
}
