package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Ziyadin23/SeatKZ/internal/accounts"
)

const (
	// The login cookie is only sent to the two addresses under this path.
	loginPath = "/api/v1/auth/telegram"
	// Where Telegram sends the browser back to. BotFather must list the full address.
	callbackPath = loginPath + "/callback"

	loginCookie = "seatkz_login"
	// How long somebody may take at Telegram.
	loginLifetime = 10 * time.Minute
	// Long enough for any page of this site, and small enough to fit in a cookie.
	maxReturnTo = 512
)

// pendingLogin is what the login cookie holds while somebody is at Telegram.
type pendingLogin struct {
	accounts.LoginAttempt
	ReturnTo string
}

// loginFailure is why a login didn't work.
type loginFailure struct {
	code  string // the ?error= value that the login page gets
	level slog.Level
	err   error // for the log only
}

// startTelegramLogin sends the browser to Telegram.
func (s *server) startTelegramLogin(w http.ResponseWriter, r *http.Request) {
	returnTo := safeReturnTo(r.URL.Query().Get("returnTo"))
	if s.Telegram == nil {
		s.backToLogin(w, r, "unavailable", returnTo)
		return
	}
	login := pendingLogin{accounts.NewLoginAttempt(), returnTo}
	to, err := s.Telegram.AuthURL(r.Context(), s.onSite(callbackPath), login.LoginAttempt)
	if err != nil {
		s.Logger.Warn("Telegram login is unavailable", "request_id", requestID(r.Context()), "error", clip(err))
		s.backToLogin(w, r, "unavailable", returnTo)
		return
	}
	value, err := json.Marshal(login)
	if err != nil {
		s.Logger.Error("login not started", "request_id", requestID(r.Context()), "error", err)
		s.backToLogin(w, r, "failed", returnTo)
		return
	}
	http.SetCookie(w, s.loginCookie(base64.RawURLEncoding.EncodeToString(value), int(loginLifetime.Seconds())))
	redirect(w, r, to)
}

// finishTelegramLogin is where Telegram sends the browser back to.
func (s *server) finishTelegramLogin(w http.ResponseWriter, r *http.Request) {
	if s.Telegram == nil {
		login, _ := readLoginCookie(r)
		s.backToLogin(w, r, "unavailable", login.ReturnTo)
		return
	}
	returnTo, failure := s.completeLogin(w, r)
	if failure != nil {
		s.Logger.Log(context.WithoutCancel(r.Context()), failure.level, "Telegram login failed",
			"request_id", requestID(r.Context()), "outcome", failure.code, "error", clip(failure.err))
		s.backToLogin(w, r, failure.code, returnTo)
		return
	}
	redirect(w, r, s.onSite(returnTo))
}

// completeLogin checks what came back and, if it is all in order, sets the session
// cookie. It returns where the person was going, also after a failure, as far as
// the login cookie says.
func (s *server) completeLogin(w http.ResponseWriter, r *http.Request) (string, *loginFailure) {
	expired := func(why string) *loginFailure {
		return &loginFailure{"expired", slog.LevelInfo, errors.New(why)}
	}
	failed := func(err error) *loginFailure { return &loginFailure{"failed", slog.LevelWarn, err} }
	broken := func(err error) *loginFailure { return &loginFailure{"failed", slog.LevelError, err} }

	login, ok := readLoginCookie(r)
	if !ok {
		return "", expired("no usable login cookie")
	}
	// Checked again: the cookie has been in the browser's hands since.
	returnTo := safeReturnTo(login.ReturnTo)

	query := r.URL.Query()
	// The cookie stays when this fails: it may belong to a newer attempt in another
	// tab, and anyone can send a browser to this address.
	if subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(login.State)) != 1 {
		return returnTo, expired("the state doesn't match the cookie")
	}
	// From here on the attempt is used up, however it ends.
	http.SetCookie(w, s.loginCookie("", -1))

	switch refusal := query.Get("error"); {
	case refusal == "access_denied":
		return returnTo, &loginFailure{"denied", slog.LevelInfo, errors.New("the person said no")}
	case refusal != "":
		return returnTo, failed(fmt.Errorf("the login server answered with error %q", refusal))
	case query.Get("code") == "":
		return returnTo, failed(errors.New("no code came back"))
	}

	who, err := s.Telegram.Identify(r.Context(), s.onSite(callbackPath), query.Get("code"), login.LoginAttempt)
	if err != nil {
		return returnTo, failed(err)
	}
	user, err := s.Accounts.UpsertTelegramUser(r.Context(), who.ID, who.Username, who.Name)
	if err != nil {
		return returnTo, broken(err)
	}
	token, err := s.Accounts.CreateSession(r.Context(), user.ID)
	if err != nil {
		return returnTo, broken(err)
	}
	http.SetCookie(w, s.cookie(token, int(accounts.SessionLifetime.Seconds())))
	return returnTo, nil
}

// loginCookie has the flags of the session cookie. SameSite=Lax still lets it come
// back, because Telegram returns the browser with a top-level GET.
func (s *server) loginCookie(value string, maxAge int) *http.Cookie {
	c := s.cookie(value, maxAge)
	c.Name, c.Path = loginCookie, loginPath
	return c
}

func readLoginCookie(r *http.Request) (pendingLogin, bool) {
	var login pendingLogin
	cookie, err := r.Cookie(loginCookie)
	if err != nil {
		return login, false
	}
	value, err := base64.RawURLEncoding.DecodeString(cookie.Value)
	if err != nil || json.Unmarshal(value, &login) != nil {
		return login, false
	}
	return login, login.State != "" && login.Nonce != "" && login.Verifier != ""
}

// onSite is the full address of a path on the website.
func (s *server) onSite(path string) string {
	if s.PublicURL == nil {
		return path
	}
	return strings.TrimSuffix(s.PublicURL.String(), "/") + path
}

// backToLogin tells the login page what went wrong. It also passes on where the
// person was going, so that a second try still ends there.
func (s *server) backToLogin(w http.ResponseWriter, r *http.Request, code, returnTo string) {
	to := "/login?error=" + code
	// The front page is where a login ends anyway.
	if returnTo = safeReturnTo(returnTo); returnTo != "/" {
		to += "&returnTo=" + url.QueryEscape(returnTo)
	}
	redirect(w, r, s.onSite(to))
}

func redirect(w http.ResponseWriter, r *http.Request, to string) {
	// A nil Content-Type stops http.Redirect from adding an HTML body.
	w.Header()["Content-Type"] = nil
	// Where a login leads is different every time.
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, to, http.StatusFound)
}

// safeReturnTo returns raw if it is certainly a path on this website, and "/"
// otherwise. A redirect that could leave the site would let anyone use our address
// to send people to theirs.
func safeReturnTo(raw string) string {
	if len(raw) > maxReturnTo {
		return "/"
	}
	// Percent-encoding can hide a slash or a line break, more than one layer deep,
	// so every layer is checked.
	for s := raw; ; {
		if !isLocalPath(s) {
			return "/"
		}
		decoded, err := url.PathUnescape(s)
		if err != nil {
			return "/"
		}
		if decoded == s {
			return raw
		}
		s = decoded
	}
}

func isLocalPath(s string) bool {
	// Browsers read a backslash as a slash and drop tabs and line breaks, so
	// "/\host" and "/<tab>/host" both lead to another website.
	if !strings.HasPrefix(s, "/") || !utf8.ValidString(s) || strings.ContainsRune(s, '\\') ||
		strings.ContainsFunc(s, func(c rune) bool { return !unicode.IsPrint(c) }) {
		return false
	}
	path := s
	if end := strings.IndexAny(s, "?#"); end >= 0 {
		path = s[:end]
	}
	// "//host" is another website, and "." and ".." can turn a path into one.
	if strings.Contains(path, "//") {
		return false
	}
	for segment := range strings.SplitSeq(path, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

// clip keeps an error to one reasonable log line. A login server that is broken may
// answer with a whole page.
func clip(err error) string {
	const limit = 300
	s := err.Error()
	if len(s) > limit {
		s = strings.ToValidUTF8(s[:limit], "") + "..."
	}
	return s
}
