package booking

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Ticket says who is at the door: the code from their QR code, or a registration
// that the organizer picked from the list. Set exactly one.
type Ticket struct {
	Code           uuid.UUID
	RegistrationID uuid.UUID
}

// Attendee is a registration as the club's organizers see it.
type Attendee struct {
	RegistrationID uuid.UUID
	Name           string
	// TelegramUsername is empty for someone who has none.
	TelegramUsername string
	Status           RegistrationStatus
	WaitlistPosition int
	RegisteredAt     time.Time
	CheckedInAt      *time.Time
}

// CheckInResult is what the person at the door sees.
type CheckInResult struct {
	AlreadyCheckedIn bool
	Attendee         Attendee
}

// CheckIn records that the holder of a ticket came, and who let them in.
//
// It changes no seats, so it doesn't lock the event and a queue at the door never
// waits for registrations. The condition is part of the UPDATE instead: of two
// scans of one ticket at the same moment, one changes the row and the other, having
// waited for it, finds nothing left to change.
//
// The UPDATE still has a transaction of its own: a statement alone commits by
// itself, also when we have stopped waiting and said ErrBusy.
func (s *Service) CheckIn(ctx context.Context, eventID uuid.UUID, ticket Ticket, by uuid.UUID) (CheckInResult, error) {
	column, value := "id", ticket.RegistrationID
	if ticket.Code != uuid.Nil {
		column, value = "ticket_code", ticket.Code
	}

	var cancelled bool
	err := s.pool.QueryRow(ctx, `SELECT cancelled_at IS NOT NULL FROM events WHERE id = $1`, eventID).Scan(&cancelled)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return CheckInResult{}, ErrEventNotFound
	case err != nil:
		return CheckInResult{}, busy(err)
	case cancelled:
		return CheckInResult{}, ErrEventCancelled
	}

	for {
		a := Attendee{Status: StatusConfirmed}
		err := s.inTx(ctx, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `
				WITH checked AS (
					UPDATE registrations
					   SET checked_in_at = now(), checked_in_by = $3
					 WHERE `+column+` = $1 AND event_id = $2
					   AND status = 'confirmed' AND checked_in_at IS NULL
					RETURNING id, user_id, created_at, checked_in_at
				)
				SELECT c.id, u.name, coalesce(u.telegram_username, ''), c.created_at, c.checked_in_at
				  FROM checked c
				  JOIN users u ON u.id = c.user_id`, value, eventID, by).
				Scan(&a.RegistrationID, &a.Name, &a.TelegramUsername, &a.RegisteredAt, &a.CheckedInAt)
		})
		if err == nil {
			return CheckInResult{Attendee: a}, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return CheckInResult{}, err
		}

		// Nothing changed. A new statement, which sees what others have committed
		// meanwhile, finds out why.
		var ticketEvent uuid.UUID
		var status string
		err = s.pool.QueryRow(ctx, `
			SELECT r.id, r.event_id, r.status, u.name, coalesce(u.telegram_username, ''),
			       r.created_at, r.checked_in_at
			  FROM registrations r
			  JOIN users u ON u.id = r.user_id
			 WHERE r.`+column+` = $1`, value).
			Scan(&a.RegistrationID, &ticketEvent, &status, &a.Name, &a.TelegramUsername,
				&a.RegisteredAt, &a.CheckedInAt)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return CheckInResult{}, ErrTicketNotFound
		case err != nil:
			return CheckInResult{}, busy(err)
		case ticketEvent != eventID:
			return CheckInResult{}, ErrTicketForAnotherEvent
		case status == "waitlisted":
			return CheckInResult{}, ErrOnWaitlist
		case status == "cancelled":
			return CheckInResult{}, ErrRegistrationCancelled
		case a.CheckedInAt != nil:
			return CheckInResult{AlreadyCheckedIn: true, Attendee: a}, nil
		}
		// Confirmed and not checked in: it changed between the two statements, for
		// example a promotion or an undo committed. Try again.
	}
}

// UndoCheckIn takes back a check-in made by mistake. It also succeeds when the
// person wasn't checked in.
func (s *Service) UndoCheckIn(ctx context.Context, eventID, registrationID uuid.UUID) error {
	var tag pgconn.CommandTag
	// In a transaction for the same reason as in CheckIn.
	err := s.inTx(ctx, func(tx pgx.Tx) (err error) {
		tag, err = tx.Exec(ctx, `
			UPDATE registrations
			   SET checked_in_at = NULL, checked_in_by = NULL
			 WHERE id = $1 AND event_id = $2`, registrationID, eventID)
		return err
	})
	if err != nil {
		return err
	}
	if tag.RowsAffected() > 0 {
		return nil
	}
	var exists bool
	err = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM events WHERE id = $1)`, eventID).Scan(&exists)
	if err != nil {
		return busy(err)
	}
	if !exists {
		return ErrEventNotFound
	}
	return ErrTicketNotFound
}
