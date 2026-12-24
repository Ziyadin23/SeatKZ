package booking

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Channel is where a student registered.
type Channel string

const (
	ChannelWeb      Channel = "web"
	ChannelTelegram Channel = "telegram"
)

// RegistrationStatus says whether a live registration holds a seat or is in line.
type RegistrationStatus string

const (
	StatusConfirmed  RegistrationStatus = "confirmed"
	StatusWaitlisted RegistrationStatus = "waitlisted"
)

// Registration is a student's live claim on an event.
type Registration struct {
	ID      uuid.UUID
	EventID uuid.UUID
	Status  RegistrationStatus
	// WaitlistPosition is 1 for the next in line, and 0 unless waitlisted.
	WaitlistPosition int
	// TicketCode is the secret in the QR code; uuid.Nil unless confirmed.
	TicketCode   uuid.UUID
	RegisteredAt time.Time
	CheckedInAt  *time.Time
}

// Register gives the user a seat while there is one, and otherwise the next place
// on the waitlist. It is safe to repeat: someone who already has a live
// registration gets it back with created false.
func (s *Service) Register(ctx context.Context, eventID, userID uuid.UUID, channel Channel) (reg Registration, created bool, err error) {
	done, err := s.waitTurn(ctx, eventID)
	if err != nil {
		return Registration{}, false, err
	}
	defer done()

	err = s.inTx(ctx, func(tx pgx.Tx) error {
		event, err := lockEvent(ctx, tx, eventID)
		if err != nil {
			return err
		}
		// This runs after the lock, so it sees what every earlier holder committed.
		// It comes before the other checks: a second press of the button, or a retry
		// after a lost answer, asks for something that already happened.
		existing, err := liveRegistration(ctx, tx, eventID, userID)
		if err != nil {
			return err
		}
		if existing != nil {
			reg = *existing
			return errUnchanged // half of the presses in a rush end here
		}
		if err := event.open(); err != nil {
			return err
		}

		reg = Registration{EventID: eventID, Status: StatusConfirmed}
		if event.confirmed >= event.capacity {
			reg.Status = StatusWaitlisted
		}
		var ticketCode uuid.UUID
		err = tx.QueryRow(ctx, `
			INSERT INTO registrations (event_id, user_id, status, channel, confirmed_at)
			VALUES ($1, $2, $3, $4, CASE WHEN $3::text = 'confirmed' THEN now() END)
			RETURNING id, ticket_code, created_at`,
			eventID, userID, reg.Status, channel).
			Scan(&reg.ID, &ticketCode, &reg.RegisteredAt)
		if err != nil {
			return err
		}
		created = true

		if reg.Status == StatusWaitlisted {
			// The newcomer is last in line, so their place is the length of the line.
			reg.WaitlistPosition = event.waiting + 1
			return count(ctx, tx, eventID, 0, 1)
		}
		reg.TicketCode = ticketCode
		return count(ctx, tx, eventID, 1, 0)
	})
	if err != nil {
		return Registration{}, false, err
	}
	return reg, created, nil
}

// CancelRegistration gives up the user's seat or place in line. A freed seat goes
// to the first person waiting, in the same transaction.
func (s *Service) CancelRegistration(ctx context.Context, eventID, userID uuid.UUID) error {
	done, err := s.waitTurn(ctx, eventID)
	if err != nil {
		return err
	}
	defer done()

	return s.inTx(ctx, func(tx pgx.Tx) error {
		event, err := lockEvent(ctx, tx, eventID)
		if err != nil {
			return err
		}
		if err := event.open(); err != nil {
			return err
		}

		// Check-in doesn't lock the event, so this row is locked as well. Otherwise a
		// ticket could be scanned between this look and the change below.
		var id uuid.UUID
		var status RegistrationStatus
		var checkedIn bool
		err = tx.QueryRow(ctx, `
			SELECT id, status, checked_in_at IS NOT NULL
			  FROM registrations
			 WHERE event_id = $1 AND user_id = $2 AND status <> 'cancelled'
			   FOR NO KEY UPDATE`, eventID, userID).
			Scan(&id, &status, &checkedIn)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotRegistered
		}
		if err != nil {
			return err
		}
		if checkedIn {
			return ErrAlreadyCheckedIn
		}

		if _, err := tx.Exec(ctx,
			`UPDATE registrations SET status = 'cancelled', cancelled_at = now() WHERE id = $1`, id); err != nil {
			return err
		}
		if status == StatusWaitlisted {
			return count(ctx, tx, eventID, 0, -1)
		}
		// The seat goes straight to the first in line, so it is never visibly free and
		// nobody can slip in ahead of the queue.
		promoted, err := promote(ctx, tx, eventID, 1)
		if err != nil {
			return err
		}
		n := len(promoted)
		return count(ctx, tx, eventID, n-1, -n)
	})
}

// promote gives seats to the first n people in line, or to everyone if fewer are
// waiting, and writes each of them a message. It returns the registrations it
// moved. The caller holds the event's lock and updates the event's counters.
func promote(ctx context.Context, tx pgx.Tx, eventID uuid.UUID, n int) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, `
		WITH next AS (
			SELECT id
			  FROM registrations
			 WHERE event_id = $1 AND status = 'waitlisted'
			 ORDER BY queue_number
			 LIMIT $2
		), promoted AS (
			UPDATE registrations r
			   SET status = 'confirmed', confirmed_at = now()
			  FROM next
			 WHERE r.id = next.id
			RETURNING r.id, r.user_id, r.event_id
		)
		INSERT INTO notifications (kind, user_id, event_id, registration_id, dedupe_key)
		SELECT 'seat_promoted', user_id, event_id, id, 'seat_promoted:' || id
		  FROM promoted
		RETURNING registration_id`, eventID, n)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// count adds to the event's two counters. It is one statement on purpose:
// PostgreSQL checks the constraints each time it writes the row, and the counters
// only agree with each other once both have moved.
func count(ctx context.Context, tx pgx.Tx, eventID uuid.UUID, confirmed, waiting int) error {
	_, err := tx.Exec(ctx, `
		UPDATE events
		   SET confirmed_count = confirmed_count + $2, waitlist_count = waitlist_count + $3
		 WHERE id = $1`, eventID, confirmed, waiting)
	return err
}

// waitlistPosition counts the line up to and including the registration r. It is 0
// for a registration that isn't waiting.
const waitlistPosition = `CASE r.status WHEN 'waitlisted' THEN (
	SELECT count(*) FROM registrations ahead
	 WHERE ahead.event_id = r.event_id AND ahead.status = 'waitlisted'
	   AND ahead.queue_number <= r.queue_number) ELSE 0 END`

// liveRegistration returns the user's registration that isn't cancelled, or nil.
func liveRegistration(ctx context.Context, tx pgx.Tx, eventID, userID uuid.UUID) (*Registration, error) {
	reg := Registration{EventID: eventID}
	var ticketCode uuid.UUID
	err := tx.QueryRow(ctx, `
		SELECT r.id, r.status, r.ticket_code, r.created_at, r.checked_in_at, `+waitlistPosition+`
		  FROM registrations r
		 WHERE r.event_id = $1 AND r.user_id = $2 AND r.status <> 'cancelled'`, eventID, userID).
		Scan(&reg.ID, &reg.Status, &ticketCode, &reg.RegisteredAt, &reg.CheckedInAt, &reg.WaitlistPosition)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if reg.Status == StatusConfirmed {
		reg.TicketCode = ticketCode
	}
	return &reg, nil
}
