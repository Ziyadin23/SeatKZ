-- +goose Up

CREATE TABLE users (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Telegram's own user id. Real ids are positive; accounts made by the
    -- development login get a negative one, so they can never collide.
    telegram_id       bigint NOT NULL UNIQUE,
    telegram_username text,
    name              text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    created_at        timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX users_username ON users (lower(telegram_username));

CREATE TABLE sessions (
    token_hash bytea PRIMARY KEY,            -- SHA-256 of the cookie, never the cookie
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL
);
CREATE INDEX sessions_user ON sessions (user_id);
CREATE INDEX sessions_expiry ON sessions (expires_at);

CREATE TABLE clubs (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name       text NOT NULL CHECK (char_length(name) BETWEEN 2 AND 80),
    created_by uuid NOT NULL REFERENCES users (id),
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX clubs_name_key ON clubs (lower(name));

CREATE TABLE club_organizers (
    club_id  uuid NOT NULL REFERENCES clubs (id) ON DELETE CASCADE,
    user_id  uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    added_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (club_id, user_id)
);
CREATE INDEX club_organizers_user ON club_organizers (user_id);

CREATE TABLE events (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    club_id         uuid NOT NULL REFERENCES clubs (id),
    title           text NOT NULL CHECK (char_length(title) BETWEEN 3 AND 120),
    description     text NOT NULL DEFAULT '' CHECK (char_length(description) <= 4000),
    location        text NOT NULL CHECK (char_length(location) BETWEEN 2 AND 200),
    starts_at       timestamptz NOT NULL,
    capacity        integer NOT NULL CHECK (capacity BETWEEN 1 AND 10000),
    confirmed_count integer NOT NULL DEFAULT 0,
    waitlist_count  integer NOT NULL DEFAULT 0 CHECK (waitlist_count >= 0),
    cancelled_at    timestamptz,
    created_by      uuid NOT NULL REFERENCES users (id),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT events_never_overbooked CHECK (confirmed_count BETWEEN 0 AND capacity),
    CONSTRAINT events_no_idle_seat
        CHECK (waitlist_count = 0 OR confirmed_count = capacity)
);
CREATE INDEX events_club ON events (club_id);
CREATE INDEX events_start ON events (starts_at, id);

CREATE TABLE registrations (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    event_id      uuid NOT NULL REFERENCES events (id),
    user_id       uuid NOT NULL REFERENCES users (id),
    status        text NOT NULL CHECK (status IN ('confirmed', 'waitlisted', 'cancelled')),
    -- Assigned under the event's lock, so for one event it is the order of arrival.
    queue_number  bigint GENERATED ALWAYS AS IDENTITY,
    -- The secret in the QR code. Shown only to the student who holds the seat.
    ticket_code   uuid NOT NULL DEFAULT gen_random_uuid() UNIQUE,
    channel       text NOT NULL CHECK (channel IN ('web', 'telegram')),
    created_at    timestamptz NOT NULL DEFAULT now(),
    confirmed_at  timestamptz,
    cancelled_at  timestamptz,
    checked_in_at timestamptz,
    checked_in_by uuid REFERENCES users (id),
    CHECK (status <> 'confirmed' OR confirmed_at IS NOT NULL),
    CHECK ((status = 'cancelled') = (cancelled_at IS NOT NULL)),
    CHECK (checked_in_at IS NULL OR status = 'confirmed')
);
CREATE UNIQUE INDEX registrations_one_live_per_student
    ON registrations (event_id, user_id) WHERE status <> 'cancelled';
CREATE INDEX registrations_waitlist
    ON registrations (event_id, queue_number) WHERE status = 'waitlisted';
CREATE INDEX registrations_user ON registrations (user_id);

CREATE TABLE notifications (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kind            text NOT NULL CHECK (kind IN
                        ('seat_promoted', 'event_reminder', 'event_changed', 'event_cancelled')),
    user_id         uuid NOT NULL REFERENCES users (id),
    event_id        uuid NOT NULL REFERENCES events (id),
    registration_id uuid NOT NULL REFERENCES registrations (id),
    dedupe_key      text NOT NULL UNIQUE,     -- the same message is never created twice
    created_at      timestamptz NOT NULL DEFAULT now(),
    attempts        integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    last_error      text,
    finished_at     timestamptz,
    outcome         text CHECK (outcome IN ('queued', 'skipped')),
    CHECK ((finished_at IS NULL) = (outcome IS NULL))
);
CREATE INDEX notifications_pending
    ON notifications (next_attempt_at) WHERE finished_at IS NULL;

-- +goose Down

DROP TABLE notifications;
DROP TABLE registrations;
DROP TABLE events;
DROP TABLE club_organizers;
DROP TABLE clubs;
DROP TABLE sessions;
DROP TABLE users;
