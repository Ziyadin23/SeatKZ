package booking

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Ziyadin23/SeatKZ/internal/oneline"
)

// EventStatus says whether an event still takes registrations.
type EventStatus string

const (
	EventUpcoming  EventStatus = "upcoming"
	EventStarted   EventStatus = "started"
	EventCancelled EventStatus = "cancelled" // wins over started
)

// Event is one event as a particular viewer sees it.
type Event struct {
	ID             uuid.UUID
	ClubID         uuid.UUID
	ClubName       string
	Title          string
	Description    string
	Location       string
	StartsAt       time.Time
	Status         EventStatus
	Capacity       int
	ConfirmedCount int
	WaitlistCount  int
	// Registration is the viewer's live registration, or nil.
	Registration *Registration
	// CanManage says that the viewer organizes the event's club.
	CanManage bool
}

// NewEvent is what an organizer fills in to publish an event.
type NewEvent struct {
	ClubID      uuid.UUID
	CreatedBy   uuid.UUID
	Title       string
	Description string
	Location    string
	StartsAt    time.Time
	Capacity    int
}

// EventChanges holds the fields to change; nil leaves a field as it is.
type EventChanges struct {
	Title       *string
	Description *string
	Location    *string
	StartsAt    *time.Time
	Capacity    *int
}

// MaxUpcoming is how many events a club may have that haven't started and weren't
// called off. Without a limit anyone could publish thousands of early ones and push
// the real events off the first page of the list.
const MaxUpcoming = 30

// CreateEvent publishes an event and returns its id.
func (s *Service) CreateEvent(ctx context.Context, e NewEvent) (uuid.UUID, error) {
	e.Title = oneline.Tidy(e.Title)
	e.Description = strings.TrimSpace(e.Description)
	e.Location = oneline.Tidy(e.Location)
	fields := checkFields(EventChanges{
		Title: &e.Title, Description: &e.Description, Location: &e.Location,
		StartsAt: &e.StartsAt, Capacity: &e.Capacity,
	})
	var past bool
	if err := s.pool.QueryRow(ctx, `SELECT $1::timestamptz <= now()`, e.StartsAt).Scan(&past); err != nil {
		return uuid.Nil, busy(err)
	}
	if past {
		fields["startsAt"] = startsInThePast
	}
	if len(fields) > 0 {
		return uuid.Nil, &ValidationError{Fields: fields}
	}

	var id uuid.UUID
	// In a transaction, so that the count still holds when the event is inserted, and
	// ErrBusy can't be said of an event that was created.
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		// One club's new events wait for each other here, so two sent at once can't
		// both count 29. It can't deadlock: publishing locks no existing event, and a
		// foreign key check doesn't wait for this kind of lock, so nobody who holds an
		// event's lock ever waits for it.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM clubs WHERE id = $1 FOR NO KEY UPDATE`, e.ClubID); err != nil {
			return err
		}
		// Counted in a statement after the lock, which sees what was published while
		// this one waited.
		var upcoming int
		err := tx.QueryRow(ctx, `
			SELECT count(*) FROM events
			 WHERE club_id = $1 AND cancelled_at IS NULL AND starts_at > now()`, e.ClubID).Scan(&upcoming)
		if err != nil {
			return err
		}
		if upcoming >= MaxUpcoming {
			return ErrTooManyEvents
		}
		return tx.QueryRow(ctx, `
			INSERT INTO events (club_id, title, description, location, starts_at, capacity, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			RETURNING id`,
			e.ClubID, e.Title, e.Description, e.Location, e.StartsAt, e.Capacity, e.CreatedBy).Scan(&id)
	})
	if err != nil {
		return uuid.Nil, err
	}
	return id, nil
}

// eventSelect reads events as one viewer sees them: $1 is the viewer's id, uuid.Nil
// for a visitor. Every query that returns events starts with it, adds its own WHERE
// and ORDER BY, and is read by scanEvent, so the columns are listed only here.
const eventSelect = `
	SELECT e.id, e.club_id, c.name, e.title, e.description, e.location, e.starts_at,
	       CASE WHEN e.cancelled_at IS NOT NULL THEN 'cancelled'
	            WHEN e.starts_at <= now() THEN 'started'
	            ELSE 'upcoming' END,
	       e.capacity, e.confirmed_count, e.waitlist_count,
	       EXISTS (SELECT 1 FROM club_organizers o WHERE o.club_id = e.club_id AND o.user_id = $1),
	       r.id, r.status, r.ticket_code, r.created_at, r.checked_in_at, ` + waitlistPosition + `
	  FROM events e
	  JOIN clubs c ON c.id = e.club_id
	  LEFT JOIN registrations r
	    ON r.event_id = e.id AND r.user_id = $1 AND r.status <> 'cancelled'`

// scanEvent reads one row of eventSelect.
func scanEvent(row pgx.Row) (Event, error) {
	var e Event
	var regID *uuid.UUID
	var status *RegistrationStatus
	var ticketCode *uuid.UUID
	var registeredAt, checkedInAt *time.Time
	var position int
	err := row.Scan(&e.ID, &e.ClubID, &e.ClubName, &e.Title, &e.Description, &e.Location, &e.StartsAt,
		&e.Status, &e.Capacity, &e.ConfirmedCount, &e.WaitlistCount, &e.CanManage,
		&regID, &status, &ticketCode, &registeredAt, &checkedInAt, &position)
	if err != nil {
		return Event{}, err
	}
	if regID != nil {
		e.Registration = &Registration{
			ID: *regID, EventID: e.ID, Status: *status, WaitlistPosition: position,
			RegisteredAt: *registeredAt, CheckedInAt: checkedInAt,
		}
		if *status == StatusConfirmed {
			e.Registration.TicketCode = *ticketCode
		}
	}
	return e, nil
}

// Event returns one event as viewer sees it. Pass uuid.Nil for a visitor who isn't
// logged in.
//
// It takes no lock: one statement reads one snapshot, so the counters and the
// viewer's registration always agree with each other.
func (s *Service) Event(ctx context.Context, eventID, viewer uuid.UUID) (Event, error) {
	e, err := scanEvent(s.pool.QueryRow(ctx, eventSelect+` WHERE e.id = $2`, viewer, eventID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Event{}, ErrEventNotFound
	}
	if err != nil {
		return Event{}, busy(err)
	}
	return e, nil
}

// UpdateEvent changes an event that hasn't started. A higher capacity gives the new
// seats to the waitlist, in order. A new start time or place is announced to
// everyone registered.
func (s *Service) UpdateEvent(ctx context.Context, eventID uuid.UUID, c EventChanges) error {
	clean := func(field **string, with func(string) string) {
		if *field != nil {
			cleaned := with(**field)
			*field = &cleaned
		}
	}
	clean(&c.Title, oneline.Tidy)
	clean(&c.Description, strings.TrimSpace)
	clean(&c.Location, oneline.Tidy)

	return s.inTx(ctx, func(tx pgx.Tx) error {
		event, err := lockEvent(ctx, tx, eventID)
		if err != nil {
			return err
		}

		// What is wrong with the request is said first, then what the event's state
		// forbids.
		fields := checkFields(c)
		place := c.Location
		if fields["location"] != "" {
			place = nil // it may hold bytes that PostgreSQL refuses even to compare
		}
		// The database compares, so that "really changed" and "in the past" mean what
		// they will mean once the values are stored.
		var past, newTime, newPlace bool
		err = tx.QueryRow(ctx, `
			SELECT coalesce($2::timestamptz <= now(), false),
			       coalesce($2::timestamptz <> starts_at, false),
			       coalesce($3::text <> location, false)
			  FROM events
			 WHERE id = $1`, eventID, c.StartsAt, place).Scan(&past, &newTime, &newPlace)
		if err != nil {
			return err
		}
		// An edit form sends the old start back. For an event that has begun, that
		// must be answered with "it has started", not with a complaint about the time.
		if past && newTime {
			fields["startsAt"] = startsInThePast
		}
		if len(fields) > 0 {
			return &ValidationError{Fields: fields}
		}
		if err := event.open(); err != nil {
			return err
		}

		capacity := event.capacity
		if c.Capacity != nil {
			capacity = *c.Capacity
		}
		if capacity < event.confirmed {
			return &CapacityError{Confirmed: event.confirmed}
		}
		// Any seats that are free now belong to the line.
		promoted, err := promote(ctx, tx, eventID, capacity-event.confirmed)
		if err != nil {
			return err
		}

		// Capacity and counters move in one statement, because neither is allowed by
		// the constraints without the other. updated_at is read from the clock rather
		// than from now(), which is when the transaction began: an update that waited
		// for the lock must still get a later value than the one it waited for.
		var updatedAt time.Time
		err = tx.QueryRow(ctx, `
			UPDATE events
			   SET title = coalesce($2, title),
			       description = coalesce($3, description),
			       location = coalesce($4, location),
			       starts_at = coalesce($5, starts_at),
			       capacity = $6,
			       confirmed_count = confirmed_count + $7,
			       waitlist_count = waitlist_count - $7,
			       updated_at = clock_timestamp()
			 WHERE id = $1
			RETURNING updated_at`,
			eventID, c.Title, c.Description, c.Location, c.StartsAt, capacity, len(promoted)).
			Scan(&updatedAt)
		if err != nil {
			return err
		}

		if !newTime && !newPlace {
			return nil
		}
		// Whoever was promoted just now is left out: their message is sent later and
		// already carries the new time and place.
		_, err = tx.Exec(ctx, `
			INSERT INTO notifications (kind, user_id, event_id, registration_id, dedupe_key)
			SELECT 'event_changed', user_id, event_id, id, 'event_changed:' || id || ':' || $2::bigint
			  FROM registrations
			 WHERE event_id = $1 AND status <> 'cancelled' AND id <> ALL($3)`,
			eventID, updatedAt.UnixMicro(), promoted)
		return err
	})
}

// CancelEvent calls an event off and tells everyone registered. Cancelling a
// cancelled event changes nothing and succeeds.
//
// Registrations keep their status: the event's cancelled_at says it all, and the
// lists still show who had a seat.
func (s *Service) CancelEvent(ctx context.Context, eventID uuid.UUID) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		event, err := lockEvent(ctx, tx, eventID)
		if err != nil {
			return err
		}
		if event.cancelled {
			return nil
		}
		if event.started {
			return ErrEventStarted
		}
		if _, err := tx.Exec(ctx,
			`UPDATE events SET cancelled_at = now(), updated_at = clock_timestamp() WHERE id = $1`,
			eventID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO notifications (kind, user_id, event_id, registration_id, dedupe_key)
			SELECT 'event_cancelled', user_id, event_id, id, 'event_cancelled:' || id
			  FROM registrations
			 WHERE event_id = $1 AND status <> 'cancelled'`, eventID)
		return err
	})
}

const startsInThePast = "Choose a time in the future."

// checkFields returns what is wrong with the fields that are set. The limits are
// those of openapi.yaml and of the table's constraints. Whether a start is in the
// past is judged separately, by the database's clock.
func checkFields(c EventChanges) map[string]string {
	fields := map[string]string{}
	text := func(name string, value *string, min, max int) {
		if value == nil {
			return
		}
		n := utf8.RuneCountInString(*value)
		var readable bool
		if name == "description" {
			// Several lines, so line breaks and tabs stay. It may also be empty.
			readable = utf8.ValidString(*value) && !strings.ContainsFunc(*value, func(r rune) bool {
				return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t'
			})
		} else {
			readable = oneline.OK(*value)
		}
		switch {
		case n < min || n > max:
			if min == 0 {
				fields[name] = fmt.Sprintf("Use at most %d characters.", max)
			} else {
				fields[name] = fmt.Sprintf("Use %d to %d characters.", min, max)
			}
		case !readable:
			fields[name] = "Remove the unusual characters and type it again."
		}
	}
	text("title", c.Title, 3, 120)
	text("description", c.Description, 0, 4000)
	text("location", c.Location, 2, 200)
	if c.Capacity != nil && (*c.Capacity < 1 || *c.Capacity > 10000) {
		fields["capacity"] = "Choose between 1 and 10000 seats."
	}
	// Answers are JSON, which writes a year with four digits. The database would
	// take a later one, and then every list with that event in it would fail.
	if c.StartsAt != nil && c.StartsAt.UTC().Year() > 9999 {
		fields["startsAt"] = "Choose an earlier date."
	}
	return fields
}
