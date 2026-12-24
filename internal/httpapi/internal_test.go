package httpapi

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Ziyadin23/SeatKZ/internal/booking"
)

// What goes wrong inside is logged, and the client learns nothing about it.
func TestPanicsAndSurprisesAreAnsweredWith500(t *testing.T) {
	t.Parallel()
	for name, broken := range map[string]handlerFunc{
		"a panic":             func(http.ResponseWriter, *http.Request) error { panic("secret detail") },
		"an unexpected error": func(http.ResponseWriter, *http.Request) error { return errors.New("secret detail") },
	} {
		var log bytes.Buffer
		s := &server{Options: Options{Logger: slog.New(slog.NewTextHandler(&log, nil))}}
		answer := httptest.NewRecorder()
		s.observe(s.handle(broken)).ServeHTTP(answer, httptest.NewRequest("GET", "/x", nil))

		if answer.Code != 500 || !strings.Contains(answer.Body.String(), `"code":"internal"`) ||
			strings.Contains(answer.Body.String(), "secret") {
			t.Errorf("%s: %d %s", name, answer.Code, answer.Body)
		}
		id := answer.Header().Get("X-Request-ID")
		for _, want := range []string{"secret detail", "status=500", "request_id=" + id} {
			if id == "" || !strings.Contains(log.String(), want) {
				t.Errorf("%s: the log lacks %q:\n%s", name, want, log.String())
			}
		}
	}
}

// The next page starts exactly after the last event: a start that lost its
// microseconds would show that event again.
func TestACursorKeepsItsPlace(t *testing.T) {
	t.Parallel()
	almaty := time.FixedZone("Almaty", 5*3600)
	for _, start := range []time.Time{
		time.Date(2030, 1, 2, 3, 4, 5, 123456000, time.UTC),
		time.Date(2030, 1, 2, 3, 4, 5, 1000, almaty),
		time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC),
	} {
		want := booking.Position{StartsAt: start, ID: uuid.New()}
		got, ok := parseCursor(cursor(want))
		if !ok || !got.StartsAt.Equal(want.StartsAt) || got.ID != want.ID {
			t.Errorf("%v came back as %+v, %v", want, got, ok)
		}
	}
}
