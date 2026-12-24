# SeatKZ: plan

Written 2026-12-23 from the project brief. The brief fixes the features and the
stack. What it left open is decided in section 1, so those calls are easy to find
and easy to change.

---

## 1. Decisions the brief left open

| Question | Decision | Why |
|---|---|---|
| Is the name free? | Yes, so SeatKZ stays for now. | On 23 December 2026 `seatkz.kz`, `seatkz.com` and `seatkz.app` were not registered, and neither GitHub nor Telegram had an account called `seatkz`. Two drawbacks: `seat.kz` belongs to somebody else, and SEAT is a car brand, so a search finds cars first. The name is easy to change until there is a domain and a bot. |
| How do people log in? | With Telegram, on the website too (OpenID Connect). No passwords, no email. | One Telegram account is one student, so "no duplicates" holds across the website **and** the bot. Unverified emails would let one person take five seats. It also means the bot can reach the student with a reminder, unless they block it. |
| Who can publish events? | Anyone logged in can create a club and becomes its organizer. An organizer can add others by @username or t.me link, and remove them. | A door usually needs more than one person scanning. A person can create at most 5 clubs and a club can have at most 30 upcoming events, so one account can't fill the public list without end. |
| When does registration close? | When the event starts. Cancelling closes then too. | After the start, the list is a record of who came. |
| Can an event be edited? | Yes, until it starts. Raising the seat limit moves the waitlist up. The limit can't go below the seats already given. Cancelling an event tells everyone. | A club will mistype a room number or find a bigger room. |
| Which messages does the bot send? | You got a seat from the waitlist, reminder 24 hours before, time or place changed, event cancelled. | A plain registration is answered on the screen where it happened, so it needs no extra message. |
| What does the reminder contain? | The ticket's QR code and an "I can't come" button. | That button gives the seat to the next person, which is the no-show problem the project exists to solve. |
| What name does the organizer see? | The Telegram name, which the student can change. | Telegram names are often nicknames, and the list is used at a door. |
| Language and time zone | English. All times are shown in `Asia/Almaty`. | An event happens in a place, so its time is that place's time, whatever the phone says. A phone can also be wrong about Almaty itself: it was at UTC+6 until March 2024, and one that hasn't been updated since would show every event an hour late. So the server sends the offset too, and the website goes by that. |
| AWS shape | One EC2 server running Docker Compose. | About $20 a month instead of $80 or more for ECS, RDS, ElastiCache and a load balancer. Section 12 says when to move. |

---

## 2. The big picture

```mermaid
flowchart TB
    Student([Student]) --> Web["Website<br/>React"]
    Student --> TG["Telegram"]
    Organizer([Organizer]) --> Web
    Web -->|REST| API["api<br/>Go"]
    TG <-->|"the bot"| API
    API -->|"transactions,<br/>row locks"| PG[("PostgreSQL")]
    API -->|"gRPC: send this message"| N["notifier<br/>Go"]
    N <-->|"queue, retries"| R[("Redis")]
    N -->|messages| TG
```

Two Go programs from one module:

- **api** serves the REST API and answers students in Telegram. Both call the same `booking`
  package, so a seat is given by exactly the same code on both channels. It also runs two
  small loops: one hands finished notifications to the notifier, one creates reminders.
- **notifier** knows nothing about seats. It receives "send this message to this chat"
  over gRPC, keeps it in a Redis queue, and gets it to Telegram with rate limiting and
  retries.

**Why is the notifier separate?** Telegram allows about 30 messages a second and is
sometimes slow or down. Reminding 500 people takes 20 seconds at best. None of that may
slow down a registration.

**Why is the bot not a program of its own?** It was, until an experiment: 400 students were
already waiting on the website when 40 more pressed Register in the bot. All 40 were served
among the first 80 and got one of the 100 seats. Each program had a line of its own (section
3), and between two lines only the database's lock decides, which doesn't know who came
first. In one program there is one line. The price: a crash or a restart stops both for a
moment.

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
`internal/booking`). Letting two go at once made the rush about 0.2 seconds shorter. But two
race to the lock, and the later one can win. In the load test that was rare, one or two
students in 500. With one at a time the line alone decides the order, which is worth more
here than 0.2 seconds, and simpler to explain.

This decides only *where* people wait. The lock is still what keeps the seats right: a
second copy of the API would have lines of its own, and an organizer who changes the seat
limit doesn't stand in one.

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
who is logged in. And a press in Telegram first travels through Telegram's servers, so of
two people who press at the same instant, the one on the website is ahead. The bot also
takes presses in groups, and those within about 50 milliseconds can change places.

Someone who cancels and registers again gets a new row and goes to the back.

### Cancelling

In one transaction: lock the event, lock the registration, mark it cancelled. If it held
a seat and someone is waiting, the first in line gets that seat, and their notification
is written in the same transaction. The seat is never visibly free in between, so nobody
can slip in ahead of the queue.

Raising the seat limit does the same for several people at once.

### Why not something else?

| Instead of locking the event | Why not here |
|---|---|
| `UPDATE events SET confirmed_count = confirmed_count + 1 WHERE id = $1 AND confirmed_count < capacity` | For taking a seat it would do, and it is correct: whoever waited for the row checks the condition again. But a registration also chooses between a seat and the waitlist and gives out a place in line, and a cancellation moves somebody up. With one lock at the start, all of them follow the same rule. |
| `SERIALIZABLE` | Correct only together with retries. When everybody wants the same row, nearly every attempt fails and starts again: in a trial with 20 clients on one row 9 of 10 attempts failed, and a few were still failing after 100 tries. |
| Optimistic locking (a version number, checked when writing) | Good when conflicts are rare. In a rush everyone wants the same row, so it ends like `SERIALIZABLE`. |
| One row per seat, taken with `SKIP LOCKED` | Good for numbered seats, and several can be given out at once. But a new seat limit means adding or removing rows, and it gives no order for the waitlist. |
| A counter in Redis | A second truth. If the program dies between the counter and the table, the two disagree. It wouldn't be faster either, because every student gets a row in PostgreSQL anyway, with a seat or a place in line. |
| Putting requests into a queue and answering later | The student would hear "we'll tell you" instead of "you have a seat". 500 registrations take less than two seconds, so there is nothing to hide behind a queue. |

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

**The ticket** in the QR code is a random UUID, so it can't be guessed, and only an organizer
of the event's club can check somebody in with it. A screenshot works like the original: the
first scan wins, and the second shows that the ticket was used. The door screen shows the
name as well. Unlike a session token the code is stored as it is, because the student has to
see it again.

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
- Delivery is *at least once*, as long as Redis keeps its data. If Telegram accepts a message
  and the answer gets lost, the notifier can't know and sends it again. A message twice is
  better than none. *Exactly once* isn't possible: Telegram takes no key by which it could
  recognise a repeated message.
- If Redis loses its data, the messages waiting in it are gone, because their rows in
  `notifications` are already finished. No seat depends on them: someone who moved up has the
  seat whether they have read the message or not. There is no deadline for accepting it.

**Is a separate service with Redis needed?** At this size, no. The loop in the API could send
the messages itself, and the `notifications` table is already a queue. The brief asked for it,
and it has a use: Telegram's limits and failures are handled in one place, and asynq brings
retries, delays and the recognition of duplicates. The price is one more program, a contract
to keep, and the gap described above.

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

It runs inside `api`, and only if `TELEGRAM_BOT_TOKEN` is set. The website works without it,
and also while Telegram can't be reached. Long polling, so it needs no public address and
works on a laptop. Telegram allows one poller per bot, so only one `api` can have the token.

Every press stands in its event's line at once, up to 1000 of them, where it waits without a
database connection. Messages go out at 25 a second, because Telegram takes about 30 from one
bot. So after a rush of 500 the last message arrives after about 24 seconds. Nobody has to wait
that long to know: Telegram lets a bot answer the press itself, with a few words at the top of
the chat, and that is no message. The answer to Register waits up to 3 seconds for the outcome
and says it, for example "You're 37th in line". If it takes longer, only the message says it.
The notifier sends with the same token and doesn't know of the bot: while both have a lot to
say, Telegram turns some messages away, and both try again.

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
| `/events/:id` | One event: seats, waitlist, register or cancel, pass it on |
| `/tickets` | My registrations and QR codes |
| `/login` | Log in with Telegram |
| `/organize` | My clubs and their events, create a club |
| `/organize/clubs/:clubId/new-event`, `/organize/events/:id/edit` | Create or edit an event |
| `/organize/events/:id` | Attendance: who has a seat, who came, who is waiting |
| `/organize/events/:id/scan` | The door: camera scanner, with search by name when a phone is dead |

**The page of an event draws the room**: one mark per seat, filled when taken, with your own
highlighted. Above 400 seats a mark stands for several. If the event is full, the waitlist
stands in a line outside, and you can see your place in it. The list of events shows a small
version with at most 20 marks.

**Pages open without a gap.** The list has each event whole, so a tap shows its page at once, and
the server is asked for news behind it. The title and the chairs move from the list into the page
and the rest fades, but a tap on the new page counts from the first moment. "Loading" appears
only after 0.3 seconds, because a word that flashes by looks like a fault. For people who asked
their phone for less motion, nothing moves.

**The first visit** waits for the script more than for anything else. So `index.html` already has
the header and the sign of loading, the script asks for all the page needs in one go, and the
fonts come after the script, which would have to share the network with them. On a simulated slow
phone the list is there after 1.5 seconds. With the fonts first it took 1.8.

**"Register" pressed before logging in is finished after it.** The tab remembers the press, and the
way back from the login has a mark in its address. It takes both. The mark alone registers nobody,
because anybody can send a link. The press alone does nothing either, and the next look at an event
uses it up, so it can't act later.

**The attendance list holds still**, because a name that slides under a finger is the wrong
person let in. The four numbers at the top choose who is listed. A check-in, here or at the
door, takes no row away (only "came" gains them), and nothing appears above the list, so what
went wrong is said in a bar at the bottom of the screen.

**The door** asks about a code once for as long as it stays in view. A yes is on the screen
for 2.5 seconds and a no for 5, unless the next person's ticket comes first. When two codes
are in one picture, such as two tickets on one phone, a yes about the first isn't followed by
a question about the second until the first has gone. Otherwise a red "Another event" would
cover the green, and the student who was let in would look refused.

**The scanner is there before the door opens.** The network at a venue is often bad, and a phone
whose browser can't read QR codes, such as an iPhone, has to download a reader of 430 KB. So the
site fetches the organizers' pages in the background for people who run a club, and the reader as
soon as "Scan at the door" is on the screen. Students download none of it. On a simulated slow
network, the time from the tap to a working scanner went from 2.8 seconds to 0.2. Each of these
pages is one file, because Safari's engine doesn't ask again for a file that another file was
waiting for: one failed download would break the page until a reload.

---

## 9. Code layout

```
cmd/{api,notifier,migrate}/       entry points: read config, wire things up, shut down cleanly
internal/booking/                 events, registrations, waitlist, check-in: every seat rule and lock
internal/clubs/                   clubs and their organizers
internal/accounts/                users, sessions, Telegram login
internal/httpapi/                 routes, JSON, errors, session middleware
internal/outbox/                  reminder loop, and the loop that calls the notifier
internal/notifier/                gRPC server, Redis queue, sending to Telegram
internal/telegram/                shared by the bot and the notifier: time format, QR image, button data
internal/oneline/                 the rule for names, titles and places: one line that can be read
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
- **The rush, in Go**: 500 students, 100 seats, everyone clicking twice at once. Exactly 100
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

One EC2 server runs Docker Compose: Caddy (HTTPS and the website's files), api, notifier,
PostgreSQL and Redis. Terraform creates the server. GitHub Actions tests, builds
the images, pushes them to GitHub's registry and deploys through AWS Systems Manager, so
there is no SSH port and no AWS key stored in GitHub.

- **Backups:** a database dump to S3 every hour. A dump this small costs nothing, and with
  a nightly one a broken disk could take a whole day of registrations with it.
- **Secrets** are in AWS Parameter Store. Apart from the account's administrator only the
  server can read them.
- **A failed deployment goes back to the previous version by itself.** Migrations are not
  undone, so each one must also work with the version before it.
- **A budget alarm** sends an email before the bill becomes a surprise.

**When to move on:** when an hour of downtime while a server is replaced is no longer
acceptable. PostgreSQL goes to RDS first, because it is the only part that can't be
recreated.

**A second copy of the API** would still give out every seat once: the load test tries it. But
each copy has lines of its own, so students in different copies would not be served in the
order they came, and only one copy could be the bot. It isn't needed for speed (section 11).

---

## 13. Not in the first version

Payments, a mobile app, chat, recommendations. Also: more languages, scanning without a
connection, and telling the student in the website that they have blocked the bot.

[ROADMAP.md](ROADMAP.md) puts what could come next in order, with reasons, and lists what
was considered and left out. [IDEA.md](IDEA.md) says why the product exists and what about it
is still unproven.
