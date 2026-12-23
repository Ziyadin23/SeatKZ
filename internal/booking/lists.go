package booking

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// The most that the unpaged lists return.
const (
	maxClubEvents = 200
	maxMyEvents   = 100
)

// Position is a place in the list of upcoming events: the start and id of the event
// that the next page comes after. The zero Position is the beginning.
//
// Paging by what was last seen, rather than by a count of rows to skip, keeps an
// event published meanwhile from pushing another one onto the next page twice. The
// id settles the order of events that start at the same time.
type Position struct {
	StartsAt time.Time
	ID       uuid.UUID
}

// UpcomingEvents returns up to limit events that haven't started and weren't called
// off, the soonest first, as viewer sees them. next is where the following page
// starts, or nil if this is the last one. limit must be at least 1.
func (s *Service) UpcomingEvents(ctx context.Context, viewer uuid.UUID, after Position, limit int) (events []Event, next *Position, err error) {
	// One more than asked for shows whether there is a next page.
	events, err = s.events(ctx, eventSelect+`
		 WHERE e.cancelled_at IS NULL AND e.starts_at > now()
		   AND (e.starts_at, e.id) > ($2, $3)
		 ORDER BY e.starts_at, e.id
		 LIMIT $4`, viewer, after.StartsAt, after.ID, limit+1)
	if err != nil {
		return nil, nil, err
	}
	if len(events) > limit {
		events = events[:limit]
		last := events[limit-1]
		next = &Position{StartsAt: last.StartsAt, ID: last.ID}
	}
	return events, next, nil
}

// ClubEvents returns a club's events, past and cancelled ones too, the latest start
// first, as viewer sees them. At most 200.
func (s *Service) ClubEvents(ctx context.Context, clubID, viewer uuid.UUID) ([]Event, error) {
	return s.events(ctx, eventSelect+`
		 WHERE e.club_id = $2
		 ORDER BY e.starts_at DESC, e.id
		 LIMIT $3`, viewer, clubID, maxClubEvents)
}

// MyEvents returns the events for which the user has a live registration, which
// every returned Event carries. Events still to come are first, the soonest at the
// top; then past ones, the latest at the top. At most 100.
func (s *Service) MyEvents(ctx context.Context, userID uuid.UUID) ([]Event, error) {
	return s.events(ctx, eventSelect+`
		 WHERE r.id IS NOT NULL
		 ORDER BY e.starts_at <= now(),
		          CASE WHEN e.starts_at > now() THEN e.starts_at END,
		          e.starts_at DESC, e.id
		 LIMIT $2`, userID, maxMyEvents)
}

// events runs a query that starts with eventSelect.
func (s *Service) events(ctx context.Context, query string, args ...any) ([]Event, error) {
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, busy(err)
	}
	events, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Event, error) { return scanEvent(row) })
	if err != nil {
		return nil, busy(err)
	}
	return events, nil
}

// Attendees returns everyone with a live registration for an event: those with a
// seat first, by name, then the waitlist in order. An event that doesn't exist has
// nobody.
//
// The names are Kazakh, Russian and English. The database's default collation sorts
// by byte, which would put "Zhanna" before "asel", so ICU's order is asked for.
func (s *Service) Attendees(ctx context.Context, eventID uuid.UUID) ([]Attendee, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT r.id, u.name, coalesce(u.telegram_username, ''), r.status,
		       CASE r.status WHEN 'waitlisted'
		            THEN row_number() OVER (PARTITION BY r.status ORDER BY r.queue_number)
		            ELSE 0 END,
		       r.created_at, r.checked_in_at
		  FROM registrations r
		  JOIN users u ON u.id = r.user_id
		 WHERE r.event_id = $1 AND r.status <> 'cancelled'
		 ORDER BY r.status <> 'confirmed',
		          (CASE r.status WHEN 'confirmed' THEN u.name END) COLLATE "und-x-icu",
		          r.queue_number`, eventID)
	if err != nil {
		return nil, busy(err)
	}
	attendees, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Attendee])
	if err != nil {
		return nil, busy(err)
	}
	return attendees, nil
}
