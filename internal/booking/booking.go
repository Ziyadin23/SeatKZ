// Package booking holds every rule about who has a seat.
//
// One rule keeps the seats correct: whatever changes who has a seat locks the event
// row first (lockEvent) and holds the lock until it commits. Changes to one event
// therefore happen one at a time, in a single lock order, while different events
// don't wait for each other's locks. See docs/PLAN.md, section 3.
//
// Who is allowed to do what is not decided here; the caller does that.
package booking

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The ways an operation can be refused.
var (
	ErrEventNotFound          = errors.New("event not found")
	ErrEventStarted           = errors.New("event has started")
	ErrEventCancelled         = errors.New("event is cancelled")
	ErrNotRegistered          = errors.New("not registered for this event")
	ErrAlreadyCheckedIn       = errors.New("already checked in")
	ErrCapacityBelowConfirmed = errors.New("capacity is below the seats already given")
	ErrTicketNotFound         = errors.New("ticket not found")
	ErrTicketForAnotherEvent  = errors.New("ticket is for another event")
	ErrOnWaitlist             = errors.New("on the waitlist, without a seat")
	ErrRegistrationCancelled  = errors.New("registration is cancelled")
	ErrTooManyEvents          = errors.New("the club has too many upcoming events")
	// ErrBusy means we gave up waiting for the database. Nothing was changed.
	ErrBusy = errors.New("busy, try again")
)

// ValidationError says what is wrong with the fields of an event, keyed by the
// names the API uses.
type ValidationError struct {
	Fields map[string]string
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("invalid event: %v", e.Fields)
}

// CapacityError is ErrCapacityBelowConfirmed with the number that the person
// changing the limit needs to be told.
type CapacityError struct {
	Confirmed int
}

func (e *CapacityError) Error() string {
	return fmt.Sprintf("%v: %d taken", ErrCapacityBelowConfirmed, e.Confirmed)
}

func (e *CapacityError) Unwrap() error { return ErrCapacityBelowConfirmed }

// Service gives and takes seats. It is safe for concurrent use, also by several
// processes on one database, each with lines of its own: all the coordination that
// keeps seats right happens in PostgreSQL.
type Service struct {
	pool *pgxpool.Pool
	// turns has a channel for each value of an event id's first byte: the line for
	// that event. It is an array because a map would grow with every made-up id that
	// somebody sends. Ids are random, so two events rarely share a line, and sharing
	// only means waiting.
	turns [256]chan struct{}
}

// New returns a Service that works on the database behind pool.
func New(pool *pgxpool.Pool) *Service {
	s := &Service{pool: pool}
	for i := range s.turns {
		// One at a time, so that nobody is passed by someone who came later. With two,
		// both race to the lock and the second can win.
		s.turns[i] = make(chan struct{}, 1)
	}
	return s
}

// waitTurn waits until this request may go to the database for the event, and
// returns the function that gives the turn back. Without it, everyone rushing one
// event would hold a connection while waiting for its lock, and the rest of the
// site would have none.
//
// Only students' changes wait here. An organizer's change goes straight to the
// lock: such changes are rare and must not stand behind a rush.
//
// So the line only decides where students wait, and in which order. The website and
// the bot share it, being one program with one Service. The row lock is still what
// keeps seats right: every copy of the program has lines of its own, and organizers
// pass them all.
//
// Go serves waiting senders in the order they came, but the language does not
// promise it.
func (s *Service) waitTurn(ctx context.Context, eventID uuid.UUID) (done func(), err error) {
	turns := s.turns[eventID[0]]
	select {
	case turns <- struct{}{}:
		return func() { <-turns }, nil
	case <-ctx.Done():
		return nil, busy(ctx.Err())
	}
}

// errUnchanged is how fn says that it found nothing to change, so that its
// transaction is rolled back rather than committed. Locking a row gives a
// transaction an id, and so even one that only looked has a COMMIT that waits for
// the disk, with the lock still held. A ROLLBACK doesn't wait.
var errUnchanged = errors.New("nothing changed")

// inTx runs fn in a transaction and commits if fn succeeds.
//
// READ COMMITTED is asked for by name, whatever the server's default is, because
// the locking depends on it: each statement after the lock takes a new snapshot and
// so sees what earlier holders of the lock committed.
func (s *Service) inTx(ctx context.Context, fn func(pgx.Tx) error) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return busy(err)
	}
	// Does nothing after a commit.
	defer tx.Rollback(context.WithoutCancel(ctx))

	err = fn(tx)
	if errors.Is(err, errUnchanged) {
		return nil
	}
	if err != nil {
		return busy(err)
	}
	// A deadline must not cut the COMMIT off half way: then nobody would know
	// whether the change happened, and ErrBusy promises that it didn't.
	return tx.Commit(context.WithoutCancel(ctx))
}

// busy turns the ways of having waited too long into ErrBusy.
func busy(err error) error {
	const (
		lockNotAvailable = "55P03"
		queryCanceled    = "57014" // what statement_timeout raises
	)
	var pgErr *pgconn.PgError
	if errors.Is(err, context.DeadlineExceeded) ||
		errors.As(err, &pgErr) && (pgErr.Code == lockNotAvailable || pgErr.Code == queryCanceled) {
		return fmt.Errorf("%w: %w", ErrBusy, err)
	}
	return err
}

// lockedEvent is what the event row said once this transaction held its lock.
type lockedEvent struct {
	capacity  int
	confirmed int
	waiting   int
	cancelled bool
	started   bool
}

// lockEvent takes the lock that every change to who has a seat goes through. Until
// the transaction ends, other such changes to this event wait here.
//
// The counters are read from the locked row itself. In READ COMMITTED a statement
// that had to wait sees the newest version of the row it locks, but everything else
// in it still comes from before the wait, so a count(*) here would be stale.
//
// FOR NO KEY UPDATE, unlike FOR UPDATE, lets rows that refer to the event, such as
// reminders, still be inserted.
func lockEvent(ctx context.Context, tx pgx.Tx, eventID uuid.UUID) (lockedEvent, error) {
	var e lockedEvent
	err := tx.QueryRow(ctx, `
		SELECT capacity, confirmed_count, waitlist_count,
		       cancelled_at IS NOT NULL, starts_at <= now()
		  FROM events
		 WHERE id = $1
		   FOR NO KEY UPDATE`, eventID).
		Scan(&e.capacity, &e.confirmed, &e.waiting, &e.cancelled, &e.started)
	if errors.Is(err, pgx.ErrNoRows) {
		return e, ErrEventNotFound
	}
	return e, err
}

// open reports why seats can no longer change hands, or nil if they can.
func (e lockedEvent) open() error {
	switch {
	case e.cancelled:
		return ErrEventCancelled
	case e.started:
		return ErrEventStarted
	}
	return nil
}
