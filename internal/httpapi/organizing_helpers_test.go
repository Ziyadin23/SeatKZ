package httpapi_test

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

type eventBody struct {
	ID   uuid.UUID `json:"id"`
	Club struct {
		ID   uuid.UUID `json:"id"`
		Name string    `json:"name"`
	} `json:"club"`
	Title          string        `json:"title"`
	Description    string        `json:"description"`
	Location       string        `json:"location"`
	StartsAt       string        `json:"startsAt"`
	Status         string        `json:"status"`
	Capacity       int           `json:"capacity"`
	ConfirmedCount int           `json:"confirmedCount"`
	WaitlistCount  int           `json:"waitlistCount"`
	MyRegistration *registration `json:"myRegistration"`
	CanManage      bool          `json:"canManage"`
}

type clubBody struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	Organizers []struct {
		ID               uuid.UUID `json:"id"`
		Name             string    `json:"name"`
		TelegramUsername *string   `json:"telegramUsername"`
	} `json:"organizers"`
}

func (c clubBody) names() string {
	names := make([]string, len(c.Organizers))
	for i, o := range c.Organizers {
		names[i] = o.Name
	}
	return strings.Join(names, ", ")
}

type attendeeBody struct {
	RegistrationID   uuid.UUID `json:"registrationId"`
	Name             string    `json:"name"`
	TelegramUsername *string   `json:"telegramUsername"`
	Status           string    `json:"status"`
	WaitlistPosition *int      `json:"waitlistPosition"`
	CheckedInAt      *string   `json:"checkedInAt"`
}

type errorBody struct {
	Error struct {
		Code    string            `json:"code"`
		Message string            `json:"message"`
		Fields  map[string]string `json:"fields"`
	} `json:"error"`
}

// items decodes a list answer.
func items[T any](t testing.TB, res response) []T {
	t.Helper()
	expect(t, "list", res, 200, "")
	var list struct {
		Items []T `json:"items"`
	}
	decode(t, res, &list)
	if list.Items == nil {
		t.Errorf("items is null: %s", res.body)
	}
	return list.Items
}

// found decodes a successful answer.
func found[T any](t testing.TB, res response, status int) T {
	t.Helper()
	expect(t, "answer", res, status, "")
	var v T
	decode(t, res, &v)
	return v
}

// expectFields checks a 422 and which fields it complains about.
func expectFields(t testing.TB, what string, res response, fields ...string) {
	t.Helper()
	expect(t, what, res, 422, "validation_failed")
	var e errorBody
	decode(t, res, &e)
	if len(e.Error.Fields) != len(fields) {
		t.Errorf("%s: complains about %v, want %v", what, e.Error.Fields, fields)
	}
	for _, field := range fields {
		// A sentence for a person, not a fragment.
		if m := e.Error.Fields[field]; !strings.HasSuffix(m, ".") || m[0] < 'A' || m[0] > 'Z' {
			t.Errorf("%s: says %q about %s: %v", what, m, field, e.Error.Fields)
		}
	}
}

func (s student) createClub(name string) uuid.UUID {
	s.app.t.Helper()
	return found[clubBody](s.app.t, s.do("POST", "/api/v1/clubs", `{"name":"`+name+`"}`), 201).ID
}

// tomorrow is a start time that is safely in the future, as JSON text.
func tomorrow() string {
	return time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
}

func clubPath(club uuid.UUID) string   { return "/api/v1/clubs/" + club.String() }
func eventPath(event uuid.UUID) string { return "/api/v1/events/" + event.String() }

// register takes a seat or a place in line over HTTP.
func (s student) register(event uuid.UUID) registration {
	s.app.t.Helper()
	return found[registration](s.app.t, s.do("POST", eventPath(event)+"/registration", ""), 201)
}

// holdRow locks the rows that a SELECT ... FOR UPDATE finds, as another request in
// the middle of its work would, until release is called.
func (a *app) holdRow(sql string, args ...any) (release func()) {
	a.t.Helper()
	tx, err := a.pool.Begin(a.ctx)
	if err != nil {
		a.t.Fatal(err)
	}
	a.t.Cleanup(func() { _ = tx.Rollback(a.ctx) })
	if _, err := tx.Exec(a.ctx, sql, args...); err != nil {
		a.t.Fatalf("%s: %v", sql, err)
	}
	return func() {
		a.t.Helper()
		if err := tx.Rollback(a.ctx); err != nil {
			a.t.Fatal(err)
		}
	}
}

// waitForLockWaiters waits until n statements in this database are waiting for a lock.
func (a *app) waitForLockWaiters(n int) {
	a.t.Helper()
	eventually(a.t, "the requests wait for the lock", func() bool {
		return a.number(`SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`) >= n
	})
}

// atOnce sends the requests so that all of them are under way before any can
// finish: the rows that lockSQL selects are held until they are all waiting.
func (a *app) atOnce(lockSQL string, id uuid.UUID, requests ...func() response) []response {
	a.t.Helper()
	release := a.holdRow(lockSQL, id)
	answers := make([]response, len(requests))
	done := make(chan struct{})
	for i, request := range requests {
		go func() {
			answers[i] = request()
			done <- struct{}{}
		}()
	}
	a.waitForLockWaiters(len(requests))
	release()
	for range requests {
		<-done
	}
	return answers
}

// statuses counts the answers by status and error code.
func statuses(t testing.TB, answers []response) map[string]int {
	counts := map[string]int{}
	for _, res := range answers {
		var e errorBody
		if len(res.body) > 0 {
			decode(t, res, &e)
		}
		key := strings.TrimSpace(e.Error.Code)
		if key == "" {
			key = "ok"
		}
		counts[key]++
	}
	return counts
}
