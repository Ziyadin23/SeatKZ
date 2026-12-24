# SeatKZ: plan

Written 2026-12-23 from the project brief. The brief fixes the features and the
stack. What it left open is decided in section 1, so those calls are easy to find
and easy to change.

---

## 1. Decisions the brief left open

| Question | Decision | Why |
|---|---|---|
| How do people log in? | With Telegram, on the website too (OpenID Connect). No passwords, no email. | One Telegram account is one student, so "no duplicates" holds across the website **and** the bot. Unverified emails would let one person take five seats. It also means the bot can always reach the student with a reminder. |
| Who can publish events? | Anyone logged in can create a club and becomes its organizer. An organizer can add others by @username, and remove them. | A door usually needs more than one person scanning. |
| When does registration close? | When the event starts. Cancelling closes then too. | After the start, the list is a record of who came. |
| Can an event be edited? | Yes, until it starts. Raising the seat limit moves the waitlist up. The limit can't go below the seats already given. Cancelling an event tells everyone. | A club will mistype a room number or find a bigger room. |
| Which messages does the bot send? | You got a seat from the waitlist, reminder 24 hours before, time or place changed, event cancelled. | A plain registration is answered on the screen where it happened, so it needs no extra message. |
| What does the reminder contain? | The ticket's QR code and an "I can't come" button. | That button gives the seat to the next person, which is the no-show problem the project exists to solve. |
| What name does the organizer see? | The Telegram name, which the student can change. | Telegram names are often nicknames, and the list is used at a door. |
| Language and time zone | English. All times are shown in `Asia/Almaty`. | An event happens in a place, so its time is that place's time, whatever the phone says. |
| AWS shape | One EC2 server running Docker Compose. | About $20 a month instead of $80 or more for ECS, RDS, ElastiCache and a load balancer. Section 12 says when to move. |

---

## 2. The big picture

```mermaid
flowchart LR
    Student([Student]) --> Web["Website<br/>React"]
    Student --> TG["Telegram"]
    Organizer([Organizer]) --> Web
    Web -->|REST| API["api<br/>Go"]
    TG <-->|updates| Bot["bot<br/>Go"]
    API -->|"transactions,<br/>row locks"| PG[("PostgreSQL")]
    Bot -->|"same booking code"| PG
    API -->|"gRPC: send this message"| N["notifier<br/>Go"]
    N <-->|"queue, retries"| R[("Redis")]
    N -->|messages| TG
```

Three Go programs from one module:

- **api** serves the REST API. It also runs two small loops: one hands finished
  notifications to the notifier, one creates reminders.
- **bot** answers students in Telegram. It calls the same `booking` package as the
  API, so a seat is given by exactly the same code on both channels.
- **notifier** knows nothing about seats. It receives "send this message to this chat"
  over gRPC, keeps it in a Redis queue, and gets it to Telegram with rate limiting and
  retries.

**Why is the notifier separate?** Telegram allows about 30 messages a second and is
sometimes slow or down. Reminding 500 people takes 20 seconds at best. None of that may
slow down a registration.

**PostgreSQL is the truth.** Redis only holds messages on their way out. If Redis loses
its data, no seat is lost.

---

## 3. The hard part: 500 students, 100 seats

### What goes wrong without a lock

Two requests both read "99 of 100 taken", both decide there is room, and both insert.
Now 101 people have a seat. Checking first and writing second is only safe if nobody
else can write in between.

### Registering

```sql
BEGIN;                                   -- READ COMMITTED, the default

-- 1. Lock the event. Everyone else registering for this event waits here.
SELECT capacity, confirmed_count, waitlist_count, starts_at, cancelled_at, now()
FROM events WHERE id = $1 FOR NO KEY UPDATE;

-- 2. Already registered? Return that registration. A double click is not an error.
SELECT ... FROM registrations
WHERE event_id = $1 AND user_id = $2 AND status <> 'cancelled';

-- 3. Seat or waitlist, decided from the numbers read under the lock.
INSERT INTO registrations (event_id, user_id, status, channel, confirmed_at)
VALUES (...) RETURNING id, queue_number, ticket_code, created_at;

-- 4. Count it.
UPDATE events SET confirmed_count = confirmed_count + 1 WHERE id = $1;

COMMIT;                                  -- releases the lock
```

Three details worth being able to explain:

- **The count lives on the locked row.** In READ COMMITTED, a statement that waited for a
  lock re-reads the locked row, but everything else in that statement still comes from
  the snapshot taken *before* the wait. So
  `SELECT capacity, (SELECT count(*) FROM registrations ...) FROM events ... FOR UPDATE`
  overbooks: the count is stale. Reading a counter from the locked row, or counting in a
  *later* statement, is correct.
- **`FOR NO KEY UPDATE`, not `FOR UPDATE`.** Inserting a row that references an event takes
  a `KEY SHARE` lock on the event. `FOR UPDATE` blocks that; `FOR NO KEY UPDATE` doesn't.
  Registrations still exclude each other, but creating reminders for the event doesn't
  have to wait.
- **The event is always locked first**, in every operation that changes who has a seat.
  One lock order means no deadlocks.

### Where everyone waits

At first, all 500 students waited for the lock inside PostgreSQL. The load test showed
what that costs. Each one who waits there holds a database connection, and the program has
20, so while one event was being rushed the whole site stood still.

Now each event has a line in the program, where waiting holds no connection, and one
registration or cancellation at a time goes to the database (`waitTurn` in
`internal/booking`). Letting two go at once made the rush about 0.2 seconds shorter, but
then a student was sometimes passed by someone who came later. Fairness is worth more here.

This decides only *where* people wait. The lock is still what keeps the seats right: the
website and the bot are two programs with a line each, and an organizer who changes the
seat limit doesn't stand in either.

### The database refuses to be wrong

The lock makes the code correct. These constraints make a future bug fail loudly instead
of overbooking quietly:

| Rule | Enforced by |
|---|---|
| Never more seats given than exist | `CHECK (confirmed_count BETWEEN 0 AND capacity)` |
| Nobody waits while a seat is free | `CHECK (waitlist_count = 0 OR confirmed_count = capacity)` |
| One live registration per student per event | partial unique index on `(event_id, user_id)` |

The first two guard the *counters*. Code that added a registration and forgot to count it
would get past them, so the tests and the load test also compare the counters with the
rows. A trigger could keep the counters right by itself, but it runs row by row: while one
seat passes from a student to the next, it would break one of the two rules for a moment
and PostgreSQL would refuse the change.

### A fair waitlist

`queue_number` comes from a sequence and is assigned while the event is locked. For one
event it is therefore exactly the order in which PostgreSQL let the requests in. The
next free seat always goes to the lowest waiting `queue_number`.

Is that also the order in which students pressed the button? Nearly. Within one program they
wait in the order in which their requests join the line. In the load test 0 to 4 of 500 were
passed on the way there, each by someone less than half a millisecond later. Two more things
can shift people who press almost together. Before joining the line, each request looks up
who is logged in. And the website and the bot have a line each, so between those two the
lock decides, for which PostgreSQL promises no order.

Someone who cancels and registers again gets a new row and goes to the back.

### Cancelling

In one transaction: lock the event, lock the registration, mark it cancelled. If it held
a seat and someone is waiting, the first in line gets that seat, and their notification
is written in the same transaction. The seat is never visibly free in between, so nobody
can slip in ahead of the queue.

Raising the seat limit does the same for several people at once.

---

## 4. Data model

```sql
CREATE TABLE users (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Telegram's own user id. Real ids are positive; accounts made by the
    -- development login get a negative one, so they can never collide.
    telegram_id       bigint NOT NULL UNIQUE,
    telegram_username text,
    name              text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    created_at        timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE sessions (
    token_hash bytea PRIMARY KEY,            -- SHA-256 of the cookie, never the cookie
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL
);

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
```

Plus the plain lookup indexes the queries need (sessions by user and by expiry, organizers
by user, events by club and by start time, registrations by user).

A cancelled registration keeps its row. The partial unique index ignores it, so the
student can register again and the history stays.

---

## 5. Notifications

### Writing the message and changing the seat can't be split

If the API committed "Dana got a seat" and then crashed before calling the notifier,
Dana would never know. So the message is a row in `notifications`, written in the same
transaction as the seat change (the **transactional outbox** pattern). A loop in the API
then:

1. takes a few unfinished rows with `FOR UPDATE SKIP LOCKED`, so several API processes can
   run the loop without sending twice;
2. drops the ones that no longer make sense: the seat was given up since, or the event is
   cancelled or has started;
3. calls `Notifier.Send` over gRPC with the row's id, and marks the row finished once the
   notifier has it. If the call fails, it tries again later with a growing delay.

A crash between 3's call and its commit sends the same id again. The notifier recognises
an id it already has, so the student gets one message.

### Reminders

Every minute the API creates an `event_reminder` for each confirmed registration whose
event starts within 24 hours. The `dedupe_key` (`event_reminder:<registration>:<start
time>`) makes repeats harmless and makes a moved event get a new reminder. Someone who got
their seat less than 24 hours before the start is not reminded, because they have only
just been told.

### The notifier

- `Send` stores the message in Redis (with the `asynq` library) and returns. A second call
  with the same id is reported as a duplicate.
- Workers send at most 25 messages a second.
- Telegram says 429: every worker waits as long as it asks. Telegram is down or answers
  5xx: retry with a growing delay, at most every five minutes. The student blocked the bot:
  give up, because retrying can't help.
- Every message carries `expires_at`, and that is the only limit on retrying. A reminder is
  worthless after the event has started, so a late one is dropped.
- Delivery is *at least once*. If Telegram accepts a message and the answer gets lost, the
  notifier can't know and sends it again. A message twice is better than none.

The contract is in [`proto/seatkz/notifier/v1/notifier.proto`](../proto/seatkz/notifier/v1/notifier.proto).

---

## 6. REST API

The contract is [`api/openapi.yaml`](../api/openapi.yaml). The website's TypeScript types
are generated from it, and the API's tests check every response against it, so the two
sides can't drift apart.

- **Sessions** are a random token in an `HttpOnly`, `SameSite=Lax` cookie. The database
  stores only its hash. Logging out deletes the row, which a JWT can't do.
- **Login** is OpenID Connect against `https://oauth.telegram.org`: authorization code flow
  with PKCE, `state` and `nonce`, asking for `openid profile telegram:bot_access`. The last
  scope is what lets the bot write to someone who logged in on the website.
- **Development login** (`DEV_LOGIN=true`) logs in with just a name, for local work and the
  load test. The API refuses to start with it when `APP_ENV=production`.
- **CSRF**: `SameSite=Lax` plus Go's `http.CrossOriginProtection`.
- **Errors** always look like `{"error": {"code": "event_started", "message": "..."}}`. The
  website switches on `code` and never on the text.

---

## 7. Telegram bot

Long polling, so it needs no public address and works on a laptop. Telegram allows one
poller per bot, so exactly one `bot` process runs.

| Command or button | Does |
|---|---|
| `/start` | Says what the bot does and lists upcoming events |
| `/start e_<event id>` | Opens one event. This is the link clubs share in chats. |
| `/events` | Upcoming events |
| `/my` | My registrations; a confirmed one shows its QR code |
| `/name Aidana Serik` | Changes the name organizers see |
| Register, Cancel, I can't come | Same `booking` functions as the website. Cancelling asks first. |

---

## 8. Website

React, TypeScript, Tailwind CSS, built by Vite and served as static files.

| Page | For |
|---|---|
| `/` | Upcoming events, grouped by day |
| `/events/:id` | One event: seats, waitlist, register or cancel |
| `/tickets` | My registrations and QR codes |
| `/login` | Log in with Telegram |
| `/organize` | My clubs and their events, create a club |
| `/organize/clubs/:clubId/new-event`, `/organize/events/:id/edit` | Create or edit an event |
| `/organize/events/:id` | Attendance: who has a seat, who came, who is waiting |
| `/organize/events/:id/scan` | The door: camera scanner, with search by name when a phone is dead |

**The signature element is the room.** Every event draws its seats: one mark per seat,
filled when taken. Your own is lit. If the event is full, the waitlist stands in a line
outside, and you can see where you are in it. It is the product's one idea, shown instead
of explained.

---

## 9. Code layout

```
cmd/{api,bot,notifier,migrate}/   entry points: read config, wire things up, shut down cleanly
internal/booking/                 events, registrations, waitlist, check-in: every seat rule and lock
internal/clubs/                   clubs and their organizers
internal/accounts/                users, sessions, Telegram login
internal/httpapi/                 routes, JSON, errors, session middleware
internal/outbox/                  reminder loop, and the loop that calls the notifier
internal/notifier/                gRPC server, Redis queue, sending to Telegram
internal/telegram/                shared by bot and notifier: time format, QR image, button data
internal/bot/                     Telegram commands and buttons
internal/config/, internal/postgres/, internal/testdb/
internal/gen/                     generated from proto/
migrations/                       SQL files, embedded into cmd/migrate
api/openapi.yaml, proto/          contracts
web/                              the website
loadtest/                         k6 scripts, the SQL that checks the result, experiments as patches
deploy/                           the two images, Caddy, the production Compose file, and the
                                  scripts that run on the server
infra/                            Terraform, the server's first start, storing the secrets
.github/                          tests and deployment
```

SQL is written by hand in the package that owns the tables. There is no ORM and no
repository layer: the locking *is* the interesting part, so it should be visible where it
happens.

---

## 10. Tests

- **Real PostgreSQL and Redis**, never mocks: the locks are what is being tested. Each test
  gets its own database, so tests run in parallel. The test PostgreSQL keeps its data in
  memory, so this is fast.
- **The rush, in Go**: 500 goroutines, 100 seats, every student clicking twice. Exactly 100
  seats, 400 waiting in positions 1 to 400, no duplicates. The calls go through several
  copies of the service, as if several programs were running. With one copy the queue in the
  program would let only one at a time through, and the lock would hardly be tested.
- **Random operations**: many goroutines register, cancel and change the seat limit at
  random, then every rule from section 3 is checked against the rows.
- **Telegram is a local fake server**, so the bot, the notifier and the login are tested
  end to end without a network.
- **A test that can't fail proves nothing**: the load test is also run with the lock and the
  constraints removed, to show that it catches overbooking.

---

## 11. Load test

k6 plays 500 logged-in students who all press "Register" at the same moment, each of them
twice. Then 30 people with seats cancel while 50 newcomers register. Afterwards SQL checks
the tables: exactly 100 seats, nobody twice, the promoted 30 are the first 30 in line.

The results, what limited the speed and what was changed because of it are in
[`docs/LOAD_TEST.md`](LOAD_TEST.md).

---

## 12. Deployment

One EC2 server runs Docker Compose: Caddy (HTTPS and the website's files), api, bot,
notifier, PostgreSQL and Redis. Terraform creates the server. GitHub Actions tests, builds
the images, pushes them to GitHub's registry and deploys through AWS Systems Manager, so
there is no SSH port and no AWS key stored in GitHub.

- **Backups:** a database dump to S3 every hour. A dump this small costs nothing, and with
  a nightly one a broken disk could take a whole day of registrations with it.
- **Secrets** are in AWS Parameter Store. Only the server can read them.
- **A failed deployment goes back to the previous version by itself.** Migrations are not
  undone, so each one must also work with the version before it.
- **A budget alarm** sends an email before the bill becomes a surprise.

**When to move on:** when an hour of downtime while a server is replaced is no longer
acceptable. PostgreSQL goes to RDS first, because it is the only part that can't be
recreated. The API already runs as several copies without changes.

---

## 13. Build order

1. Tables and the registration endpoint, with the rush test. Everything depends on this.
2. The rest of the REST API, the notifier, and the website, in parallel against the
   contracts above.
3. The bot, the load test, then deployment.
4. Everything running together, checked in a browser, then the README.

## 14. Not in the first version

Payments, a mobile app, chat, recommendations. Also: more languages, scanning without a
connection, and telling the student in the website that they have blocked the bot.
