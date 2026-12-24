package outbox

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Ziyadin23/SeatKZ/internal/booking"
)

// reminders returns "registration id:dedupe key" of every reminder, sorted.
func (e *env) reminders() []string {
	e.t.Helper()
	rows, err := e.pool.Query(e.ctx, `SELECT registration_id::text || ' ' || dedupe_key
		FROM notifications WHERE kind = 'event_reminder' ORDER BY 1`)
	if err != nil {
		e.t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

func (e *env) reminderOf(seats ...seat) []string {
	e.t.Helper()
	var out []string
	for _, s := range seats {
		var unix int64
		e.scan(`SELECT floor(extract(epoch FROM starts_at))::bigint FROM events WHERE id = $1`, s.event)(&unix)
		out = append(out, fmt.Sprintf("%s event_reminder:%s:%d", s.id, s.id, unix))
	}
	slices.Sort(out)
	return out
}

// confirmedBefore sets how long before the start the seat was confirmed.
func (e *env) confirmedBefore(s seat, lead time.Duration) {
	e.t.Helper()
	e.exec(`UPDATE registrations r SET confirmed_at = v.starts_at - $2::interval
		FROM events v WHERE v.id = r.event_id AND r.id = $1`, s.id, lead)
}

func TestWhoIsReminded(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	tomorrow := e.event(10 * time.Hour)
	later := e.event(25 * time.Hour)
	started := e.event(-time.Hour)
	off := e.event(10 * time.Hour)
	e.exec(`UPDATE events SET cancelled_at = now() WHERE id = $1`, off)

	early := e.register(tomorrow, "confirmed")
	e.confirmedBefore(early, 72*time.Hour)
	justEarlyEnough := e.register(tomorrow, "confirmed")
	e.confirmedBefore(justEarlyEnough, 24*time.Hour+time.Minute)
	justTooLate := e.register(tomorrow, "confirmed")
	e.confirmedBefore(justTooLate, 24*time.Hour-time.Minute)
	justNow := e.register(tomorrow, "confirmed")
	e.exec(`UPDATE registrations SET confirmed_at = now() WHERE id = $1`, justNow.id)

	e.register(tomorrow, "waitlisted")
	// A seat that was given up keeps the time it was confirmed.
	e.confirmedBefore(e.register(tomorrow, "cancelled"), 72*time.Hour)
	e.confirmedBefore(e.register(later, "confirmed"), 72*time.Hour)
	e.confirmedBefore(e.register(started, "confirmed"), 72*time.Hour)
	e.confirmedBefore(e.register(off, "confirmed"), 72*time.Hour)

	for range 3 {
		e.remind()
	}
	first := e.reminderOf(early, justEarlyEnough)
	if got := e.reminders(); !slices.Equal(got, first) {
		t.Fatalf("reminders\n got %v\nwant %v", got, first)
	}

	// A moved event is reminded about again, under the new time.
	e.exec(`UPDATE events SET starts_at = starts_at + interval '1 hour' WHERE id = $1`, tomorrow)
	e.confirmedBefore(early, 72*time.Hour)
	e.confirmedBefore(justEarlyEnough, 48*time.Hour)
	e.confirmedBefore(justTooLate, 23*time.Hour)
	e.confirmedBefore(justNow, time.Hour)
	e.remind()
	e.remind()
	want := append(e.reminderOf(early, justEarlyEnough), first...)
	slices.Sort(want)
	if got := e.reminders(); !slices.Equal(got, want) {
		t.Errorf("after the move\n got %v\nwant %v", got, want)
	}
}

func TestCancellingBeforeTheReminderIsSent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	seats := booking.New(e.pool)
	event, err := seats.CreateEvent(e.ctx, booking.NewEvent{
		ClubID: e.club, CreatedBy: e.organizer, Title: "Blitz night", Location: "Room 101",
		StartsAt: time.Now().Add(48 * time.Hour), Capacity: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	students := []uuid.UUID{e.user(e.nextTelegramID()), e.user(e.nextTelegramID())}
	for _, student := range students {
		if _, _, err := seats.Register(e.ctx, event, student, booking.ChannelWeb); err != nil {
			t.Fatal(err)
		}
	}
	// Two days pass.
	e.exec(`UPDATE events SET starts_at = now() + interval '10 hours' WHERE id = $1`, event)
	e.exec(`UPDATE registrations SET confirmed_at = now() - interval '38 hours' WHERE event_id = $1`, event)
	e.remind()

	if err := seats.CancelRegistration(e.ctx, event, students[0]); err != nil {
		t.Fatal(err)
	}
	e.relay()

	var cancelled, kept string
	e.scan(`SELECT id::text FROM notifications WHERE user_id = $1`, students[0])(&cancelled)
	e.scan(`SELECT id::text FROM notifications WHERE user_id = $1`, students[1])(&kept)
	if r := e.row(cancelled); r.outcome != "skipped" || r.lastError != "the registration was cancelled" {
		t.Errorf("the one who cancelled: %+v", r)
	}
	if got := e.notifier.byID(t); len(got) != 1 || got[kept] == nil {
		t.Errorf("sent %v", got)
	}
}

func TestRunMakesRemindersAndSendsThem(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.box.remindEvery, e.box.relayEvery = 20*time.Millisecond, 20*time.Millisecond
	due := e.register(e.event(10*time.Hour), "confirmed")
	e.confirmedBefore(due, 72*time.Hour)
	stop := run(t, e.box)
	eventually(t, "the reminder", func() bool { return len(e.notifier.got()) == 1 })

	// One that becomes due later is picked up by a later turn of the loops.
	next := e.register(e.event(10*time.Hour), "confirmed")
	e.confirmedBefore(next, 72*time.Hour)
	eventually(t, "the second reminder", func() bool { return len(e.notifier.got()) == 2 })
	stop()

	got := e.notifier.got()
	if got[0].GetEventReminder().GetTicketCode() != due.ticket || got[1].GetEventReminder().GetTicketCode() != next.ticket {
		t.Errorf("sent %v", got)
	}
}
