// Package accounts holds users and their login sessions.
package accounts

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ziyadin23/SeatKZ/internal/oneline"
)

var (
	// ErrInvalidName is returned for a name that isn't one line of 1 to 100
	// characters with something to see in it.
	ErrInvalidName = errors.New("name must be 1 to 100 characters that can be seen")
	ErrNoUser      = errors.New("no such user")
)

const maxName = 100

// User is a person. There is one per Telegram account.
type User struct {
	ID         uuid.UUID
	TelegramID int64
	// TelegramUsername is empty for someone who has none.
	TelegramUsername string
	Name             string
}

// Club is a club as it appears in a person's list of clubs.
type Club struct {
	ID   uuid.UUID
	Name string
}

// Service reads and writes users and sessions.
type Service struct {
	pool *pgxpool.Pool
}

// New returns a Service that works on the database behind pool.
func New(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool}
}

// CleanName tidies a name, and checks that it can be shown on the door's list and
// fits the users table.
func CleanName(name string) (string, error) {
	name = oneline.Tidy(name)
	if !oneline.OK(name) || utf8.RuneCountInString(name) > maxName {
		return "", ErrInvalidName
	}
	return name, nil
}

// UpsertTelegramUser finds or creates the user with this Telegram id. The username
// follows Telegram, and is taken away from anyone else who still has it. The name is
// only set when the user is created, because people can change it here afterwards.
func (s *Service) UpsertTelegramUser(ctx context.Context, telegramID int64, username, name string) (User, error) {
	// A Telegram name is not the user's choice for this site, so instead of refusing
	// one that doesn't fit, take out what it can't hold and cut it to size. White space
	// is tidied first, or stripping a line break would glue two words together.
	name = oneline.Strip(oneline.Tidy(name))
	if runes := []rune(name); len(runes) > maxName {
		name = string(runes[:maxName])
	}
	// And again, for a space that stripping or cutting has doubled or left at an end.
	if name = oneline.Tidy(name); !oneline.OK(name) {
		name = "Student"
	}
	// Every press in the bot comes through here before it stands in an event's line.
	// Nearly always there is nothing to change, and a read, unlike a write, doesn't
	// wait for the disk.
	u, err := scanUser(s.pool.QueryRow(ctx, `
		SELECT id, telegram_id, coalesce(telegram_username, ''), name
		  FROM users u
		 WHERE telegram_id = $1 AND telegram_username IS NOT DISTINCT FROM nullif($2, '')
		   AND NOT EXISTS (SELECT 1 FROM users other
		                    WHERE lower(other.telegram_username) = lower($2) AND other.id <> u.id)`,
		telegramID, username))
	if !errors.Is(err, pgx.ErrNoRows) {
		return u, err
	}
	u, err = scanUser(s.pool.QueryRow(ctx, `
		INSERT INTO users (telegram_id, telegram_username, name)
		VALUES ($1, nullif($2, ''), $3)
		ON CONFLICT (telegram_id) DO UPDATE SET telegram_username = excluded.telegram_username
		RETURNING id, telegram_id, coalesce(telegram_username, ''), name`,
		telegramID, username, name))
	if err != nil || u.TelegramUsername == "" {
		return u, err
	}
	// Telegram usernames move between people, so ours can be out of date. Whoever
	// logs in with one has it now; organizers are looked up by it.
	//
	// This is a statement of its own on purpose: in one transaction with the insert,
	// two people who had swapped usernames could deadlock, and a login would fail.
	// Several logins with one name can't deadlock either, as they lock in id order.
	_, err = s.pool.Exec(ctx, `
		UPDATE users SET telegram_username = NULL
		 WHERE id IN (SELECT id FROM users
		               WHERE lower(telegram_username) = lower($1) AND id <> $2
		               ORDER BY id
		                 FOR NO KEY UPDATE)`, u.TelegramUsername, u.ID)
	if err != nil {
		return User{}, err
	}
	return u, nil
}

// UpsertDevUser is the development login: the same name is always the same user.
func (s *Service) UpsertDevUser(ctx context.Context, name string) (User, error) {
	name, err := CleanName(name)
	if err != nil {
		return User{}, err
	}
	return s.UpsertTelegramUser(ctx, devTelegramID(name), "", name)
}

// devTelegramID derives a negative id from a name. Real Telegram ids are positive,
// so a development account can never be mistaken for a real one.
func devTelegramID(name string) int64 {
	sum := sha256.Sum256([]byte(name))
	// Shifting leaves 63 bits, so the number fits int64 and the result is negative.
	return -int64(binary.BigEndian.Uint64(sum[:8])>>1) - 1
}

// Rename changes the name that organizers see.
func (s *Service) Rename(ctx context.Context, userID uuid.UUID, name string) (User, error) {
	name, err := CleanName(name)
	if err != nil {
		return User{}, err
	}
	u, err := scanUser(s.pool.QueryRow(ctx, `
		UPDATE users SET name = $2 WHERE id = $1
		RETURNING id, telegram_id, coalesce(telegram_username, ''), name`, userID, name))
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNoUser
	}
	return u, err
}

// Clubs returns the clubs that the user organizes, by name.
func (s *Service) Clubs(ctx context.Context, userID uuid.UUID) ([]Club, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT c.id, c.name
		  FROM club_organizers o
		  JOIN clubs c ON c.id = o.club_id
		 WHERE o.user_id = $1
		 ORDER BY lower(c.name)`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Club])
}

func scanUser(row pgx.Row) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.TelegramID, &u.TelegramUsername, &u.Name)
	return u, err
}
