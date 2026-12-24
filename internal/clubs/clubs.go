// Package clubs holds clubs and the people who run them.
//
// Every change to who organizes a club locks the club's row first. Two changes to
// one club therefore happen one after the other, and the second sees what the first
// left behind.
package clubs

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ziyadin23/SeatKZ/internal/oneline"
)

// MaxPerPerson is how many clubs one person may create. Being added to somebody
// else's club doesn't count, or others could use up a person's clubs for them.
const MaxPerPerson = 5

// The ways an operation can be refused.
var (
	ErrClubNotFound    = errors.New("club not found")
	ErrNotOrganizer    = errors.New("not an organizer of this club")
	ErrNameTaken       = errors.New("club name is taken")
	ErrTooManyClubs    = errors.New("too many clubs")
	ErrUserNotFound    = errors.New("no user with that username")
	ErrLastOrganizer   = errors.New("a club needs at least one organizer")
	ErrInvalidName     = errors.New("club name must be 2 to 80 characters that can be seen")
	ErrInvalidUsername = errors.New("not a Telegram username")
)

// Club is a club and, except when it was only just created, its organizers.
type Club struct {
	ID   uuid.UUID
	Name string
	// Organizers is in the order they were added.
	Organizers []Organizer
}

// Organizer is one of the people who run a club.
type Organizer struct {
	ID   uuid.UUID
	Name string
	// TelegramUsername is empty for someone who has none.
	TelegramUsername string
}

// Service reads and writes clubs. Apart from the organizer check that every change
// repeats under the club's lock, who may call what is decided by the caller.
type Service struct {
	pool *pgxpool.Pool
}

// New returns a Service that works on the database behind pool.
func New(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool}
}

// Create makes a club with founder as its organizer. The Club it returns has no
// Organizers filled in.
func (s *Service) Create(ctx context.Context, founder uuid.UUID, name string) (Club, error) {
	name = oneline.Tidy(name)
	if n := utf8.RuneCountInString(name); n < 2 || n > 80 || !oneline.OK(name) {
		return Club{}, ErrInvalidName
	}

	club := Club{Name: name}
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		// One person's requests wait for each other here, so two sent at once can't
		// both count four clubs and both create a fifth.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE`, founder); err != nil {
			return err
		}
		var created int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM clubs WHERE created_by = $1`, founder).Scan(&created); err != nil {
			return err
		}
		if created >= MaxPerPerson {
			return ErrTooManyClubs
		}
		// The unique index on lower(name) is what keeps names apart, also between two
		// people who ask at the same moment.
		err := tx.QueryRow(ctx, `INSERT INTO clubs (name, created_by) VALUES ($1, $2) RETURNING id`,
			name, founder).Scan(&club.ID)
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.ConstraintName == "clubs_name_key" {
			return ErrNameTaken
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO club_organizers (club_id, user_id) VALUES ($1, $2)`, club.ID, founder)
		return err
	})
	if err != nil {
		return Club{}, err
	}
	return club, nil
}

// Get returns a club with its organizers.
func (s *Service) Get(ctx context.Context, clubID uuid.UUID) (Club, error) {
	return load(ctx, s.pool, clubID)
}

// CheckOrganizer returns nil if the user organizes the club, ErrClubNotFound if
// there is no such club, and ErrNotOrganizer otherwise.
func (s *Service) CheckOrganizer(ctx context.Context, clubID, userID uuid.UUID) error {
	return checkOrganizer(ctx, s.pool, clubID, userID)
}

// AddOrganizer lets the person with this Telegram username run the club, on behalf
// of by. The @ is optional, case doesn't matter, and a t.me link to the person does
// as well. Adding someone twice changes nothing and succeeds.
func (s *Service) AddOrganizer(ctx context.Context, clubID, by uuid.UUID, username string) (Club, error) {
	if utf8.RuneCountInString(username) > 64 || strings.ContainsRune(username, 0) {
		return Club{}, ErrInvalidUsername
	}
	// Telegram's "copy link" gives https://t.me/name.
	username = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(username), "https://"), "t.me/")
	username = strings.TrimPrefix(username, "@")
	if username == "" {
		return Club{}, ErrInvalidUsername
	}
	return s.change(ctx, clubID, by, func(tx pgx.Tx) error {
		var userID uuid.UUID
		err := tx.QueryRow(ctx, `SELECT id FROM users WHERE lower(telegram_username) = lower($1)`, username).
			Scan(&userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUserNotFound
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO club_organizers (club_id, user_id) VALUES ($1, $2)
			ON CONFLICT DO NOTHING`, clubID, userID)
		return err
	})
}

// RemoveOrganizer takes userID off the club's organizers, on behalf of by, who may
// be the same person. It succeeds when userID wasn't an organizer. The last
// organizer stays, because a club nobody runs can't be fixed.
func (s *Service) RemoveOrganizer(ctx context.Context, clubID, by, userID uuid.UUID) (Club, error) {
	return s.change(ctx, clubID, by, func(tx pgx.Tx) error {
		var others int
		err := tx.QueryRow(ctx, `SELECT count(*) FROM club_organizers WHERE club_id = $1 AND user_id <> $2`,
			clubID, userID).Scan(&others)
		if err != nil {
			return err
		}
		// by is an organizer, so if there is nobody else, userID is by: the last one.
		if others == 0 {
			return ErrLastOrganizer
		}
		_, err = tx.Exec(ctx, `DELETE FROM club_organizers WHERE club_id = $1 AND user_id = $2`, clubID, userID)
		return err
	})
}

// change runs fn with the club's row locked and by confirmed as one of its
// organizers, and returns the club as fn left it.
func (s *Service) change(ctx context.Context, clubID, by uuid.UUID, fn func(pgx.Tx) error) (Club, error) {
	var club Club
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM clubs WHERE id = $1 FOR NO KEY UPDATE`, clubID); err != nil {
			return err
		}
		// Asked again now that nothing can change the answer: someone who was removed
		// while waiting here must not go on to remove the person who removed them.
		if err := checkOrganizer(ctx, tx, clubID, by); err != nil {
			return err
		}
		if err := fn(tx); err != nil {
			return err
		}
		var err error
		club, err = load(ctx, tx, clubID)
		return err
	})
	if err != nil {
		return Club{}, err
	}
	return club, nil
}

// inTx asks for READ COMMITTED by name because the locking depends on it: each
// statement after the lock takes a new snapshot and so sees what earlier holders of
// the lock committed.
func (s *Service) inTx(ctx context.Context, fn func(pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, fn)
}

// querier is the pool or a transaction.
type querier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

func checkOrganizer(ctx context.Context, q querier, clubID, userID uuid.UUID) error {
	var organizes bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM club_organizers o WHERE o.club_id = c.id AND o.user_id = $2)
		  FROM clubs c
		 WHERE c.id = $1`, clubID, userID).Scan(&organizes)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrClubNotFound
	case err != nil:
		return err
	case !organizes:
		return ErrNotOrganizer
	}
	return nil
}

func load(ctx context.Context, q querier, clubID uuid.UUID) (Club, error) {
	club := Club{ID: clubID}
	err := q.QueryRow(ctx, `SELECT name FROM clubs WHERE id = $1`, clubID).Scan(&club.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return Club{}, ErrClubNotFound
	}
	if err != nil {
		return Club{}, err
	}
	rows, err := q.Query(ctx, `
		SELECT u.id, u.name, coalesce(u.telegram_username, '')
		  FROM club_organizers o
		  JOIN users u ON u.id = o.user_id
		 WHERE o.club_id = $1
		 ORDER BY o.added_at, u.id`, clubID)
	if err != nil {
		return Club{}, err
	}
	club.Organizers, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Organizer])
	if err != nil {
		return Club{}, err
	}
	return club, nil
}
