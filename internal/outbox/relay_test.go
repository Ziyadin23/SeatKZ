package outbox

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/Ziyadin23/SeatKZ/internal/booking"
	notifierv1 "github.com/Ziyadin23/SeatKZ/internal/gen/seatkz/notifier/v1"
)

func TestEachKindArrivesWithItsFields(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event(10 * time.Hour)
	promoted := e.register(event, "confirmed")
	reminded := e.register(event, "confirmed")
	moved := e.register(event, "waitlisted")
	offEvent := e.event(20 * time.Hour)
	e.exec(`UPDATE events SET cancelled_at = now() WHERE id = $1`, offEvent)
	off := e.register(offEvent, "confirmed")

	ids := map[string]seat{
		e.notify(seatPromoted, promoted):  promoted,
		e.notify(eventReminder, reminded): reminded,
		e.notify(eventChanged, moved):     moved,
		e.notify(eventCancelled, off):     off,
	}
	if e.relay() {
		t.Error("a batch that wasn't full reports more to do")
	}

	got := e.notifier.byID(t)
	if len(got) != len(ids) {
		t.Fatalf("%d messages arrived, want %d", len(got), len(ids))
	}
	for id, s := range ids {
		req := got[id]
		if req == nil {
			t.Fatalf("row %s was not sent", id)
		}
		var startsAt time.Time
		e.scan(`SELECT starts_at FROM events WHERE id = $1`, s.event)(&startsAt)
		event := req.GetEvent()
		if req.GetChatId() != s.telegramID || !req.GetExpiresAt().AsTime().Equal(startsAt) ||
			event.GetId() != s.event.String() || event.GetTitle() != "Blitz night" ||
			event.GetLocation() != "Room 101" || event.GetClubName() != "Chess Club" ||
			!event.GetStartsAt().AsTime().Equal(startsAt) {
			t.Errorf("row %s: %v", id, req)
		}
		if r := e.row(id); r.outcome != "queued" || r.attempts != 0 {
			t.Errorf("row %s: %+v", id, r)
		}
		switch m := req.GetMessage().(type) {
		case *notifierv1.SendRequest_SeatPromoted:
			if s.id != promoted.id || m.SeatPromoted.GetTicketCode() != promoted.ticket {
				t.Errorf("promotion: %v", req)
			}
		case *notifierv1.SendRequest_EventReminder:
			if s.id != reminded.id || m.EventReminder.GetTicketCode() != reminded.ticket {
				t.Errorf("reminder: %v", req)
			}
		case *notifierv1.SendRequest_EventChanged:
			if s.id != moved.id {
				t.Errorf("change: %v", req)
			}
		case *notifierv1.SendRequest_EventCancelled:
			if s.id != off.id {
				t.Errorf("cancellation: %v", req)
			}
		default:
			t.Errorf("row %s has no message", id)
		}
	}
}

func TestACancellationStaysUsefulForAnHour(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ids := map[string]bool{}
	for _, startsIn := range []time.Duration{-3 * time.Hour, 30 * time.Minute} {
		event := e.event(startsIn)
		e.exec(`UPDATE events SET cancelled_at = now() WHERE id = $1`, event)
		ids[e.notify(eventCancelled, e.register(event, "confirmed"))] = true
	}
	e.relay()
	got := e.notifier.byID(t)
	for id := range ids {
		left := time.Until(got[id].GetExpiresAt().AsTime())
		if left < 59*time.Minute || left > 61*time.Minute {
			t.Errorf("expires in %v, want an hour", left)
		}
	}
}

func TestMessagesThatNoLongerMakeSenseAreSkipped(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	soon := e.event(10 * time.Hour)
	started := e.event(-time.Minute)
	off := e.event(10 * time.Hour)
	e.exec(`UPDATE events SET cancelled_at = now() WHERE id = $1`, off)

	cases := []struct {
		kind   string
		event  uuid.UUID
		status string
		reason string // "" means it is sent
	}{
		{seatPromoted, soon, "confirmed", ""},
		{seatPromoted, soon, "cancelled", "the registration was cancelled"},
		{seatPromoted, soon, "waitlisted", "no seat"},
		{seatPromoted, started, "confirmed", "the event has started"},
		{seatPromoted, off, "confirmed", "the event was cancelled"},
		{eventReminder, soon, "confirmed", ""},
		{eventReminder, soon, "cancelled", "the registration was cancelled"},
		{eventReminder, soon, "waitlisted", "no seat"},
		{eventReminder, started, "confirmed", "the event has started"},
		{eventReminder, off, "confirmed", "the event was cancelled"},
		{eventChanged, soon, "confirmed", ""},
		{eventChanged, soon, "waitlisted", ""},
		{eventChanged, soon, "cancelled", "the registration was cancelled"},
		{eventChanged, started, "confirmed", "the event has started"},
		{eventChanged, off, "waitlisted", "the event was cancelled"},
		{eventCancelled, off, "confirmed", ""},
		{eventCancelled, off, "waitlisted", ""},
		{eventCancelled, started, "confirmed", ""},
	}
	ids := make([]string, len(cases))
	for i, c := range cases {
		ids[i] = e.notify(c.kind, e.register(c.event, c.status))
	}
	// Development accounts, whose ids are negative, get nothing at all.
	for i, kind := range []string{seatPromoted, eventReminder, eventChanged, eventCancelled} {
		event := soon
		if kind == eventCancelled {
			event = off
		}
		cases = append(cases, struct {
			kind   string
			event  uuid.UUID
			status string
			reason string
		}{kind, event, "confirmed", "no Telegram account"})
		ids = append(ids, e.notify(kind, e.registerAs(event, "confirmed", int64(-1-i))))
	}

	e.relay()

	got := e.notifier.byID(t)
	for i, c := range cases {
		r := e.row(ids[i])
		want := row{outcome: "queued"}
		if c.reason != "" {
			want = row{outcome: "skipped", lastError: c.reason}
		}
		if r.outcome != want.outcome || r.lastError != want.lastError || (got[ids[i]] != nil) != (c.reason == "") {
			t.Errorf("case %d, %s for %s: %+v, sent %v, want %+v", i, c.kind, c.status, r, got[ids[i]] != nil, want)
		}
	}
	if !strings.Contains(e.logs.String(), `"skip_reasons"`) {
		t.Errorf("the log doesn't say why: %s", e.logs)
	}
}

func TestRowsThatAreNotDueWait(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event(10 * time.Hour)
	id := e.notify(eventChanged, e.register(event, "confirmed"))
	e.exec(`UPDATE notifications SET next_attempt_at = now() + interval '1 hour' WHERE id = $1`, id)
	e.relay()
	if len(e.notifier.tried()) != 0 || e.row(id).outcome != "" {
		t.Errorf("a row that isn't due was taken: %+v", e.row(id))
	}
}

func TestBatchesAreTakenOldestFirst(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.box.batchSize = 3
	event := e.event(10 * time.Hour)
	var ids []string
	for range 7 {
		ids = append(ids, e.notify(eventChanged, e.register(event, "confirmed")))
	}
	// The last one written is the oldest, so that the order can't come for free.
	e.exec(`UPDATE notifications SET created_at = now() - interval '1 hour' WHERE id = $1`, ids[6])
	ids = append(ids[6:], ids[:6]...)
	for i, want := range []bool{true, true, false} {
		if more := e.relay(); more != want {
			t.Errorf("batch %d: more %v, want %v", i, more, want)
		}
	}
	if got := strings.Join(e.notifier.tried(), " "); got != strings.Join(ids, " ") {
		t.Errorf("order\n got %s\nwant %v", got, ids)
	}
}

func TestAFailedSendIsRetriedAfterADoublingWait(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.notifier.set(func(context.Context, *notifierv1.SendRequest) error {
		return status.Error(codes.Unavailable, "Redis is away")
	})
	event := e.event(10 * time.Hour)
	first := e.notify(eventChanged, e.register(event, "confirmed"))
	second := e.notify(eventChanged, e.register(event, "confirmed"))

	if e.relay() {
		t.Error("a failed batch asks to run again at once")
	}
	// The others would fail too, so the batch ends at the first failure.
	if got := e.notifier.tried(); len(got) != 1 || got[0] != first {
		t.Fatalf("tried %v", got)
	}
	if r := e.row(second); r.attempts != 0 || r.outcome != "" {
		t.Errorf("the second row was touched: %+v", r)
	}
	e.exec(`UPDATE notifications SET next_attempt_at = now() + interval '1 hour' WHERE id = $1`, second)

	e.exec(`UPDATE notifications SET attempts = 0, next_attempt_at = now() WHERE id = $1`, first)

	for i, seconds := range []int{1, 2, 4, 8, 16, 32, 60, 60, 60} {
		e.exec(`UPDATE notifications SET next_attempt_at = now() WHERE id = $1`, first)
		began := time.Now()
		e.relay()
		r := e.row(first)
		// Some of the wait is over by the time the row is read, on a busy computer
		// more of it.
		want, passed := time.Duration(seconds)*time.Second, time.Since(began)
		if r.attempts != i+1 || r.outcome != "" || !strings.Contains(r.lastError, "Redis is away") ||
			r.wait > want || r.wait < want-passed {
			t.Errorf("after failure %d: %+v, want a wait of %v, of which %v have passed", i+1, r, want, passed)
		}
	}

	e.notifier.set(nil)
	e.exec(`UPDATE notifications SET next_attempt_at = now() WHERE id = $1`, first)
	e.relay()
	if r := e.row(first); r.outcome != "queued" || r.attempts != 9 {
		t.Errorf("after recovery: %+v", r)
	}
}

func TestTheNotifierIsDownAndComesBack(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	// An address where nothing listens yet.
	listener := freeAddress(t)
	e.box.notifier = client(t, listener)
	e.box.relayEvery = 20 * time.Millisecond

	// Far enough ahead that the reminder loop adds no rows of its own.
	event := e.event(30 * time.Hour)
	var ids []string
	for range 3 {
		ids = append(ids, e.notify(eventChanged, e.register(event, "confirmed")))
	}
	run(t, e.box)
	eventually(t, "a failed attempt", func() bool { return e.row(ids[0]).attempts >= 1 })

	back := &fakeNotifier{}
	back.serve(t, listener)
	eventually(t, "every row to be queued", func() bool {
		return e.number(`SELECT count(*) FROM notifications WHERE outcome = 'queued'`) == len(ids)
	})
	if got := back.byID(t); len(got) != len(ids) {
		t.Errorf("%d messages arrived", len(got))
	}
}

func TestARejectedMessageIsNotRetried(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event(10 * time.Hour)
	var ids []string
	for range 3 {
		ids = append(ids, e.notify(eventChanged, e.register(event, "confirmed")))
	}
	e.notifier.set(func(_ context.Context, req *notifierv1.SendRequest) error {
		if req.GetId() == ids[1] {
			return status.Error(codes.InvalidArgument, "chat_id must be positive")
		}
		return nil
	})
	e.relay()
	e.relay()

	if got := e.notifier.tried(); len(got) != 3 {
		t.Errorf("tried %d times, want once each", len(got))
	}
	for i, id := range ids {
		r := e.row(id)
		switch {
		case i != 1 && r.outcome != "queued":
			t.Errorf("row %d: %+v", i, r)
		case i == 1 && (r.outcome != "skipped" || !strings.Contains(r.lastError, "chat_id must be positive")):
			t.Errorf("row %d: %+v", i, r)
		}
	}
	if !strings.Contains(e.logs.String(), `"level":"ERROR","msg":"the notifier rejected a message"`) {
		t.Errorf("no error in the log: %s", e.logs)
	}
}

type panicking struct {
	notifierv1.NotifierServiceClient
	on string
}

func (p panicking) Send(ctx context.Context, req *notifierv1.SendRequest, opts ...grpc.CallOption) (*notifierv1.SendResponse, error) {
	if req.GetId() == p.on {
		panic("something nobody thought of")
	}
	return p.NotifierServiceClient.Send(ctx, req, opts...)
}

func TestAPanicOnOneRowDoesNotStopTheOthers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event(10 * time.Hour)
	var ids []string
	for range 3 {
		ids = append(ids, e.notify(eventChanged, e.register(event, "confirmed")))
	}
	e.box.notifier = panicking{e.box.notifier, ids[0]}
	e.relay()

	if r := e.row(ids[0]); r.outcome != "" || r.attempts != 1 || r.wait <= 0 || !strings.Contains(r.lastError, "nobody thought of") {
		t.Errorf("the bad row: %+v", r)
	}
	for _, id := range ids[1:] {
		if r := e.row(id); r.outcome != "queued" {
			t.Errorf("another row: %+v", r)
		}
	}
	if !strings.Contains(e.logs.String(), "panic while sending a message") {
		t.Errorf("no panic in the log: %s", e.logs)
	}
}

func TestALoopOutlivesErrorsAndPanics(t *testing.T) {
	t.Parallel()
	logs := &logBuffer{}
	box := New(nil, nil, slog.New(slog.NewTextHandler(logs, nil)))
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	done := make(chan struct{})
	go func() {
		defer close(done)
		box.every(ctx, "testing", time.Millisecond, func(context.Context) (bool, error) {
			calls++
			switch calls {
			case 1:
				return false, errors.New("no database")
			case 2:
				panic("out of bounds")
			case 3:
				return true, nil
			}
			cancel()
			return false, nil
		})
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the loop didn't go on")
	}
	if calls != 4 || !strings.Contains(logs.String(), "no database") || !strings.Contains(logs.String(), "out of bounds") {
		t.Errorf("%d calls, log: %s", calls, logs)
	}
}

func TestASlowNotifierIsNotWaitedForToTheEnd(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.box.batchTime = 300 * time.Millisecond
	var connections []int32
	var mu sync.Mutex
	e.notifier.set(func(context.Context, *notifierv1.SendRequest) error {
		mu.Lock()
		connections = append(connections, e.pool.Stat().AcquiredConns())
		mu.Unlock()
		// The slowness under test.
		<-time.After(100 * time.Millisecond)
		return nil
	})
	event := e.event(10 * time.Hour)
	for range 20 {
		e.notify(eventChanged, e.register(event, "confirmed"))
	}

	if !e.relay() {
		t.Error("a batch that was cut short has more to do")
	}
	queued := e.number(`SELECT count(*) FROM notifications WHERE outcome = 'queued'`)
	if queued < 1 || queued > 5 {
		t.Errorf("%d rows were sent in 300ms at 100ms each", queued)
	}
	if queued != len(e.notifier.got()) {
		t.Errorf("%d marked, %d sent", queued, len(e.notifier.got()))
	}
	mu.Lock()
	defer mu.Unlock()
	for _, n := range connections {
		if n != 1 {
			t.Errorf("%d connections in use during a send, want 1", n)
		}
	}
}

func TestASilentNotifierTimesOut(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.box.sendTimeout = 100 * time.Millisecond
	e.notifier.set(func(ctx context.Context, _ *notifierv1.SendRequest) error {
		<-ctx.Done()
		return ctx.Err()
	})
	event := e.event(10 * time.Hour)
	id := e.notify(eventChanged, e.register(event, "confirmed"))

	start := time.Now()
	e.relay()
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("the batch took %v", took)
	}
	if r := e.row(id); r.outcome != "" || r.attempts != 1 || !strings.Contains(r.lastError, "DeadlineExceeded") {
		t.Errorf("%+v", r)
	}
}

// Nothing a relay holds may be in the way of the people using the site.
func TestSeatsChangeHandsWhileAMessageIsBeingSent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	seats := booking.New(e.pool)
	event, err := seats.CreateEvent(e.ctx, booking.NewEvent{
		ClubID: e.club, CreatedBy: e.organizer, Title: "Blitz night", Location: "Room 101",
		StartsAt: time.Now().Add(48 * time.Hour), Capacity: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	holder, waiting := e.user(e.nextTelegramID()), e.user(e.nextTelegramID())
	for _, user := range []uuid.UUID{holder, waiting} {
		if _, _, err := seats.Register(e.ctx, event, user, booking.ChannelWeb); err != nil {
			t.Fatal(err)
		}
	}
	if err := seats.CancelRegistration(e.ctx, event, holder); err != nil {
		t.Fatal(err)
	}

	var during error
	e.notifier.set(func(context.Context, *notifierv1.SendRequest) error {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _, err := seats.Register(ctx, event, holder, booking.ChannelWeb)
		during = errors.Join(err,
			seats.CancelRegistration(ctx, event, waiting),
			seats.CancelEvent(ctx, event))
		return nil
	})
	e.relay()
	if during != nil {
		t.Errorf("during a send: %v", during)
	}
	if len(e.notifier.got()) != 1 {
		t.Errorf("%d messages sent", len(e.notifier.got()))
	}
}

func TestTwoRelaysDeliverEveryRowOnce(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	const rows = 400
	// Far enough ahead that the reminder loop adds no rows of its own.
	event := e.event(30 * time.Hour)
	s := e.register(event, "confirmed")
	e.exec(`INSERT INTO notifications (kind, user_id, event_id, registration_id, dedupe_key)
		SELECT 'seat_promoted', $1, $2, $3, 'row ' || i FROM generate_series(1, $4) i`, s.user, event, s.id, rows)

	// The first call is held until a second one is in flight, which can only happen
	// if the other relay could take other rows while these are locked.
	var mu sync.Mutex
	inFlight, calls := 0, 0
	overlap := make(chan struct{})
	var once sync.Once
	e.notifier.set(func(context.Context, *notifierv1.SendRequest) error {
		mu.Lock()
		inFlight++
		calls++
		first := calls == 1
		if inFlight == 2 {
			once.Do(func() { close(overlap) })
		}
		mu.Unlock()
		defer func() {
			mu.Lock()
			inFlight--
			mu.Unlock()
		}()
		if first {
			// Shorter than the database's limit on an idle transaction.
			select {
			case <-overlap:
			case <-time.After(5 * time.Second):
			}
		}
		return nil
	})

	second := New(e.pool, client(t, e.notifier.serve(t, "127.0.0.1:0")), e.box.log)
	for _, box := range []*Outbox{e.box, second} {
		box.relayEvery = 20 * time.Millisecond
		box.sendTimeout, box.batchTime = 20*time.Second, time.Minute
		run(t, box)
	}
	eventually(t, "every row to be queued", func() bool {
		return e.number(`SELECT count(*) FROM notifications WHERE outcome = 'queued'`) == rows
	})
	select {
	case <-overlap:
	default:
		t.Error("the two relays never worked at the same time")
	}
	if got, tried := e.notifier.byID(t), e.notifier.tried(); len(got) != rows || len(tried) != rows {
		t.Errorf("%d rows delivered in %d calls, want %d in %d", len(got), len(tried), rows, rows)
	}
}

// Counted from when the event was called off, not from when the row is relayed:
// a notifier that was down for days must not announce old news.
func TestAnOldCancellationIsNotAnnounced(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event(-72 * time.Hour)
	e.exec(`UPDATE events SET cancelled_at = now() - interval '96 hours' WHERE id = $1`, event)
	id := e.notify(eventCancelled, e.register(event, "confirmed"))
	e.relay()
	// The notifier gets it and drops it, because it has expired.
	if expires := e.notifier.byID(t)[id].GetExpiresAt().AsTime(); expires.After(time.Now()) {
		t.Errorf("still worth sending until %v", expires)
	}
}

// What an organizer does while the notifier is down reaches a student once, not
// once for every edit.
func TestEditsMadeWhileTheNotifierIsDownArriveAsOne(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event(48 * time.Hour)
	seat := e.register(event, "confirmed")
	moveTo := func(startsIn time.Duration) {
		t.Helper()
		e.exec(`UPDATE events SET starts_at = now() + $2::interval WHERE id = $1`, event, startsIn)
		e.confirmedBefore(seat, 72*time.Hour)
		e.remind()
	}
	var changes []string
	for _, startsIn := range []time.Duration{10 * time.Hour, 11 * time.Hour, 12 * time.Hour} {
		moveTo(startsIn)
		changes = append(changes, e.notify(eventChanged, seat))
	}

	for e.relay() {
	}
	var reminders, notices []string
	for _, req := range e.notifier.got() {
		if req.GetEventReminder() != nil {
			reminders = append(reminders, req.GetId())
		} else {
			notices = append(notices, req.GetId())
		}
	}
	if len(reminders) != 1 || !slices.Equal(notices, changes[2:]) {
		t.Errorf("%d reminders and notices %v, want 1 reminder and only the last notice %v", len(reminders), notices, changes[2:])
	}
	if r := e.row(changes[0]); r.outcome != "skipped" || r.lastError != "a newer change is waiting" {
		t.Errorf("the first notice: %+v", r)
	}
}

// A reminder that was overtaken by a move is forgotten, not marked as dealt with,
// so that it is written again if the event moves back.
func TestAnEventThatMovesBackIsStillRemindedOf(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	event := e.event(10 * time.Hour)
	e.confirmedBefore(e.register(event, "confirmed"), 72*time.Hour)
	e.remind()
	first := e.reminders()

	e.exec(`UPDATE events SET starts_at = starts_at + interval '7 days' WHERE id = $1`, event)
	e.relay()
	if got := e.notifier.got(); len(got) != 0 {
		t.Fatalf("a reminder a week early: %v", got)
	}
	e.exec(`UPDATE events SET starts_at = starts_at - interval '7 days' WHERE id = $1`, event)
	e.remind()
	e.relay()
	if got := e.reminders(); !slices.Equal(got, first) || len(e.notifier.got()) != 1 {
		t.Errorf("reminders %v, sent %d, want the first one again and sent", got, len(e.notifier.got()))
	}
}
