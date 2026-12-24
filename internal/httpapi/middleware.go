package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/google/uuid"

	"github.com/Ziyadin23/SeatKZ/internal/accounts"
)

const (
	sessionCookie = "seatkz_session"
	maxBody       = 64 << 10
)

type (
	requestIDKey struct{}
	userKey      struct{}
)

// recorder remembers what was answered, for the access log and panic recovery.
type recorder struct {
	http.ResponseWriter
	status  int
	written bool
}

func (r *recorder) WriteHeader(status int) {
	if !r.written {
		r.status, r.written = status, true
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *recorder) Write(b []byte) (int, error) {
	r.written = true
	return r.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the real writer.
func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// observe gives each request an id, logs it, and turns a panic into a 500 instead
// of a dropped connection.
func (s *server) observe(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := uuid.NewString()
		w.Header().Set("X-Request-ID", id)
		r = r.WithContext(context.WithValue(r.Context(), requestIDKey{}, id))
		rec := &recorder{ResponseWriter: w, status: http.StatusOK}

		defer func() {
			if v := recover(); v != nil {
				// net/http's own way to abort a response; it expects to see it.
				if v == http.ErrAbortHandler {
					panic(v)
				}
				s.Logger.Error("panic", "request_id", id, "panic", v, "stack", string(debug.Stack()))
				if !rec.written {
					writeJSON(rec, errInternal.status, errInternal.body())
				}
			}
			s.Logger.LogAttrs(r.Context(), slog.LevelInfo, "request",
				slog.String("request_id", id),
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.Int("status", rec.status),
				slog.Duration("duration", time.Since(start)))
		}()
		next.ServeHTTP(rec, r)
	})
}

func requestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

func limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		next.ServeHTTP(w, r)
	})
}

// limitTime gives up on a request after a while and answers that the site is busy.
// Without it, a request to a database that has stopped answering could wait for
// ever, holding one of the connections.
func (s *server) limitTime(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), s.RequestTimeout)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// finishAnyway lets a change to a seat run to its end even if the browser goes
// away: a student who closed the tab finds their seat when they come back. The
// time limit inside it still applies.
func finishAnyway(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithoutCancel(r.Context())))
	})
}

// withSession puts the person behind the session cookie into the context. A
// missing, unknown or expired cookie just means nobody is logged in.
func (s *server) withSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(sessionCookie)
		if err != nil {
			next.ServeHTTP(w, r)
			return
		}
		user, err := s.Accounts.UserBySession(r.Context(), cookie.Value)
		switch {
		case err == nil:
			r = r.WithContext(context.WithValue(r.Context(), userKey{}, user))
		case !errors.Is(err, accounts.ErrNoSession):
			s.writeError(w, r, err)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func currentUser(ctx context.Context) (accounts.User, bool) {
	user, ok := ctx.Value(userKey{}).(accounts.User)
	return user, ok
}

// loggedIn refuses visitors before the handler looks at anything else.
func loggedIn(h func(http.ResponseWriter, *http.Request, accounts.User) error) handlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		user, ok := currentUser(r.Context())
		if !ok {
			return errUnauthenticated
		}
		return h(w, r, user)
	}
}
