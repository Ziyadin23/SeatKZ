package outbox

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	notifierv1 "github.com/Ziyadin23/SeatKZ/internal/gen/seatkz/notifier/v1"
)

// The values of notifications.kind.
const (
	seatPromoted   = "seat_promoted"
	eventReminder  = "event_reminder"
	eventChanged   = "event_changed"
	eventCancelled = "event_cancelled"
)

// message is a due row with everything it takes to write the message, as things are
// now and not as they were when the row was made. The fields are in the order of
// the SELECT in relay.
type message struct {
	ID         uuid.UUID
	Kind       string
	ChatID     int64
	EventID    uuid.UUID
	Title      string
	Location   string
	StartsAt   time.Time
	ClubName   string
	Status     string // of the registration
	TicketCode uuid.UUID
	Cancelled  bool // the event
	Started    bool
	ExpiresAt  time.Time
	Moved      bool // a reminder for a start time the event no longer has
	Replaced   bool // a change with a newer one waiting behind it
	Attempts   int
}

// tally counts what happened to one batch, for the log.
type tally struct {
	queued, skipped, failed int
	reasons                 map[string]int // why rows were skipped
}

// relay hands one batch of due messages to the notifier. It reports whether there
// is likely more to do right away.
//
// The rows stay locked, and on one connection, while the notifier is called. Other
// processes skip locked rows and take different ones.
func (o *Outbox) relay(ctx context.Context) (bool, error) {
	// Marks for messages already handed over are worth saving during a shutdown,
	// so the database work isn't cancelled with ctx.
	dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), o.batchTime+o.sendTimeout+10*time.Second)
	defer cancel()

	tx, err := o.pool.BeginTx(dbCtx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return false, err
	}
	// Does nothing after a commit.
	defer tx.Rollback(dbCtx)

	rows, err := tx.Query(dbCtx, `
		SELECT n.id, n.kind, u.telegram_id,
		       e.id, e.title, e.location, e.starts_at, c.name,
		       r.status, r.ticket_code,
		       e.cancelled_at IS NOT NULL, e.starts_at <= now(),
		       -- Somebody should still hear that an event is off shortly after it
		       -- would have started. Counted from when it was called off and not
		       -- from now, or a notifier back after days would announce old news.
		       CASE n.kind WHEN 'event_cancelled' THEN greatest(e.starts_at, e.cancelled_at + interval '1 hour')
		                   ELSE e.starts_at END,
		       n.kind = 'event_reminder' AND n.dedupe_key <> `+reminderKey+`,
		       -- Every notice is written with the event as it is now, so two that
		       -- waited together would say the same.
		       n.kind = 'event_changed' AND EXISTS (
		           SELECT 1 FROM notifications later
		            WHERE later.finished_at IS NULL AND later.kind = n.kind
		              AND later.registration_id = n.registration_id
		              AND (later.created_at, later.id) > (n.created_at, n.id)),
		       n.attempts
		  FROM notifications n
		  JOIN users u ON u.id = n.user_id
		  JOIN events e ON e.id = n.event_id
		  JOIN clubs c ON c.id = e.club_id
		  JOIN registrations r ON r.id = n.registration_id
		 WHERE n.finished_at IS NULL AND n.next_attempt_at <= now()
		 ORDER BY n.created_at, n.id
		 LIMIT $1
		   FOR UPDATE OF n SKIP LOCKED`, o.batchSize)
	if err != nil {
		return false, err
	}
	due, err := pgx.CollectRows(rows, pgx.RowToStructByPos[message])
	if err != nil {
		return false, err
	}

	done := tally{reasons: map[string]int{}}
	start := time.Now()
	cutShort, notifierDown := false, false
	for _, m := range due {
		if ctx.Err() != nil || time.Since(start) >= o.batchTime {
			cutShort = true
			break
		}
		notifierDown, err = o.deliver(dbCtx, tx, m, &done)
		if err != nil {
			return false, err
		}
		if notifierDown {
			break
		}
	}
	if err := tx.Commit(dbCtx); err != nil {
		return false, err
	}

	if done.queued+done.skipped+done.failed > 0 {
		attrs := []any{"queued", done.queued, "skipped", done.skipped, "failed", done.failed}
		if done.skipped > 0 {
			attrs = append(attrs, "skip_reasons", done.reasons)
		}
		o.log.Info("messages relayed", attrs...)
	}
	return !notifierDown && (cutShort || len(due) == o.batchSize), nil
}

// deliver deals with one row. It reports that the notifier isn't taking messages
// when there is no point in trying the rest. An error means the database failed.
func (o *Outbox) deliver(ctx context.Context, tx pgx.Tx, m message, done *tally) (notifierDown bool, err error) {
	if reason := m.obsolete(); reason != "" {
		done.skipped++
		done.reasons[reason]++
		if m.Moved {
			// Deleted, not marked: if the event moves back, remind has to be able to
			// write this reminder again.
			_, err := tx.Exec(ctx, `DELETE FROM notifications WHERE id = $1`, m.ID)
			return false, err
		}
		return false, finish(ctx, tx, m.ID, "skipped", reason)
	}

	log := o.log.With("id", m.ID, "kind", m.Kind)
	err = o.send(ctx, m)
	var crashed *panicError
	switch {
	case err == nil:
		done.queued++
		return false, finish(ctx, tx, m.ID, "queued", "")

	case errors.As(err, &crashed):
		// Only this row is put off, so that it can't hold up the others.
		log.Error("panic while sending a message", "error", err, "stack", string(crashed.stack))
		done.failed++
		return false, postpone(ctx, tx, m.ID, err.Error())

	case status.Code(err) == codes.InvalidArgument:
		// Sending the same thing again can't go better.
		log.Error("the notifier rejected a message", "error", status.Convert(err).Message())
		done.skipped++
		done.reasons["rejected by the notifier"]++
		return false, finish(ctx, tx, m.ID, "skipped", "rejected by the notifier: "+status.Convert(err).Message())

	default:
		log.Warn("the notifier didn't take a message", "attempt", m.Attempts+1,
			slog.String("code", status.Code(err).String()), "error", err)
		done.failed++
		return true, postpone(ctx, tx, m.ID, err.Error())
	}
}

// obsolete says why the message no longer makes sense, or "" if it does.
func (m message) obsolete() string {
	switch {
	case m.ChatID <= 0:
		// The development login's accounts have negative ids.
		return "no Telegram account"
	case m.Kind == eventCancelled:
		// Worth knowing whatever else has happened since.
		return ""
	case m.Cancelled:
		return "the event was cancelled"
	case m.Started:
		return "the event has started"
	case m.Status == "cancelled":
		return "the registration was cancelled"
	case m.Kind != eventChanged && m.Status != "confirmed":
		return "no seat"
	case m.Moved:
		return "the event moved"
	case m.Replaced:
		return "a newer change is waiting"
	}
	return ""
}

type panicError struct {
	value any
	stack []byte
}

func (p *panicError) Error() string { return fmt.Sprintf("panic: %v", p.value) }

func (o *Outbox) send(ctx context.Context, m message) (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = &panicError{v, debug.Stack()}
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, o.sendTimeout)
	defer cancel()
	_, err = o.notifier.Send(ctx, m.request())
	return err
}

// request is the message as the notifier wants it. The row's id makes sending it
// twice harmless.
func (m message) request() *notifierv1.SendRequest {
	req := &notifierv1.SendRequest{
		Id:        m.ID.String(),
		ChatId:    m.ChatID,
		ExpiresAt: timestamppb.New(m.ExpiresAt),
		Event: &notifierv1.Event{
			Id:       m.EventID.String(),
			Title:    m.Title,
			Location: m.Location,
			StartsAt: timestamppb.New(m.StartsAt),
			ClubName: m.ClubName,
		},
	}
	switch m.Kind {
	case seatPromoted:
		req.Message = &notifierv1.SendRequest_SeatPromoted{
			SeatPromoted: &notifierv1.SeatPromoted{TicketCode: m.TicketCode.String()}}
	case eventReminder:
		req.Message = &notifierv1.SendRequest_EventReminder{
			EventReminder: &notifierv1.EventReminder{TicketCode: m.TicketCode.String()}}
	case eventChanged:
		req.Message = &notifierv1.SendRequest_EventChanged{EventChanged: &notifierv1.EventChanged{}}
	case eventCancelled:
		req.Message = &notifierv1.SendRequest_EventCancelled{EventCancelled: &notifierv1.EventCancelled{}}
	}
	return req
}

// finish marks a row as dealt with. why is kept for a skipped one.
func finish(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome, why string) error {
	_, err := tx.Exec(ctx, `
		UPDATE notifications
		   SET finished_at = clock_timestamp(), outcome = $2, last_error = coalesce(nullif($3, ''), last_error)
		 WHERE id = $1`, id, outcome, why)
	return err
}

// postpone counts a failed attempt and sets the next one 1, 2, 4 ... at most 60
// seconds from now. clock_timestamp(), because now() is when the batch began.
func postpone(ctx context.Context, tx pgx.Tx, id uuid.UUID, why string) error {
	_, err := tx.Exec(ctx, `
		UPDATE notifications
		   SET attempts = attempts + 1, last_error = $2,
		       next_attempt_at = clock_timestamp()
		           + least(power(2, least(attempts, 6)), 60) * interval '1 second'
		 WHERE id = $1`, id, why)
	return err
}
