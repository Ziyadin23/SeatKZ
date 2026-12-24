# SeatKZ

[![CI](https://github.com/Ziyadin23/SeatKZ/actions/workflows/ci.yml/badge.svg)](https://github.com/Ziyadin23/SeatKZ/actions/workflows/ci.yml)

Event registration for student clubs, on a website and in Telegram. A club publishes an
event with a limited number of seats, and a student takes one with a tap. When the event
is full, the next student joins the waitlist, and when someone cancels, the first in line
gets the seat automatically. The day before, the bot reminds everyone who has a seat and
sends their QR code. At the door the organizer scans it and sees who came.

- **Never overbooks.** 500 students press Register at the same moment for 100 seats:
  exactly 100 get one and nobody gets two. [Measured](docs/LOAD_TEST.md), with and
  without the lock that makes it true.
- **A fair waitlist.** A freed seat goes to the first in line in the same transaction, so
  nobody can slip in ahead of the queue.
- **One line, wherever they register.** The website and the bot both know people by their
  Telegram account, give out seats with the same code, and serve one event in one order.
- **Fewer empty seats.** The reminder has an "I can't come" button that passes the seat on.
- **A quick door.** The scanner runs in the phone's browser. It catches a ticket used
  twice or meant for another event, and finds people by name when their phone is dead.
- **Messages survive a crash.** Each one is written in the same transaction as the change
  it reports. If a program or Telegram is down, it arrives later, up to the start of the
  event.

**Stack:** Go 1.26 · PostgreSQL 17 · REST (OpenAPI) · gRPC · Redis 7 · React 19 ·
TypeScript · Tailwind CSS 4 · Docker · GitHub Actions · AWS (Terraform)

<p>
  <img src="docs/images/waitlist.png" width="270" alt="A full event on a phone: every seat in the room is taken, seven people stand in line and your place, the third, is marked.">
  <img src="docs/images/ticket.png" width="270" alt="A ticket on a phone with its QR code.">
  <img src="docs/images/door.png" width="270" alt="The door scanner after a valid ticket: a green screen with the student's name and the words Seat confirmed, let them in.">
</p>
<p>
  <img src="docs/images/home.png" width="820" alt="The list of upcoming events, grouped by day. Each event shows how full it is.">
</p>
<p>
  <img src="docs/images/attendance.png" width="820" alt="The organizer's attendance page: 22 with a seat, 14 came, 8 not yet, 2 waiting, and the list of names, each with a button to check them in.">
</p>

The clubs, events and people in the pictures are made up.

## How it works

```mermaid
flowchart TB
    Student([Student]) --> Web["Website<br/>React"]
    Student <--> TG["Telegram"]
    Organizer([Organizer]) --> Web
    Web -->|REST| API["api<br/>Go"]
    TG <-->|"the bot"| API
    API -->|"1 · seat + message<br/>in one transaction"| PG[("PostgreSQL<br/>the truth")]
    API -->|"2 · gRPC: send this message"| N["notifier<br/>Go"]
    N <-->|"3 · queue and retries"| R[("Redis")]
    N -->|"4 · at most 25 a second"| TG
```

- **api** serves the website and answers students in Telegram. Both use the same Go package
  for seats, and for one event they stand in the same line. It also creates the reminders and
  hands finished messages to the notifier.
- **notifier** knows nothing about seats. It gets a message to Telegram: with a rate limit,
  retries, and a time after which the message is no longer worth sending. A slow Telegram
  never slows down a registration.

If Redis loses its data, no seat is lost, only the messages that were waiting in it.
[docs/PLAN.md](docs/PLAN.md) has the decisions behind this and the reasons for them.

## 500 students, 100 seats

Two requests both read "99 of 100 taken", both decide there is room, and both write. Now
101 students have a seat. So a registration locks the event first, and everyone else who
wants that event waits for a moment:

```sql
BEGIN;
SELECT capacity, confirmed_count, ... FROM events WHERE id = $1 FOR NO KEY UPDATE;
-- Seat or waitlist? Decided from the numbers on the locked row.
INSERT INTO registrations ...;
UPDATE events SET confirmed_count = confirmed_count + 1 WHERE id = $1;
COMMIT;
```

- **The count is on the locked row.** Counting the registrations in the statement that
  takes the lock would overbook: after the wait, PostgreSQL re-reads the locked row, but
  the count still comes from before it.
- **The database refuses to be wrong.** `CHECK (confirmed_count BETWEEN 0 AND capacity)`
  and a unique index on each student's live registration turn a future bug into an error
  instead of a 101st guest. Code that forgot to count would get past the first one, so the
  tests also compare the counters with the rows.
- **The queue number is given out under the lock**, so the order of the line is the order
  in which the database let people in.
- **The rush waits in the program, not in the database.** Whoever waits for the lock holds
  one of the API's 20 database connections. In the first version a rush on one event
  therefore held up the whole site: the list of events, which takes 1.4 ms, took 0.5 s.
  Now each event has a line in the program: one student at a time goes to the database, and
  the others wait without a connection.

The load test lets 500 students press Register at the same instant, twice each, and then
checks the tables:

| | Seats given | Registered twice | Failed requests, of 1000 |
|---|---|---|---|
| **The program as it is** | **100** | **0** | **0** |
| Lock removed, constraints kept | 100 | 0 | 61–101 |
| Lock and constraints removed | 119 | 31–42 | 0 |

Three runs each, on a laptop. In the last two rows the line in the program is removed too,
because it would hide the missing lock. [docs/LOAD_TEST.md](docs/LOAD_TEST.md) has the
setup, how the slowdown was found and fixed, how fair the line is, what a slow disk does,
and what wasn't tested.

## Run it

You need Docker (or Podman), Go 1.26 and Node.js 22.22 or newer.

```bash
git clone https://github.com/Ziyadin23/SeatKZ.git
cd SeatKZ
docker compose up -d --wait    # PostgreSQL and Redis
make migrate
DEV_LOGIN=true make api        # keeps running; use a second terminal for the website
```

```bash
cd web
npm ci
npm run dev                    # http://localhost:5173
```

`DEV_LOGIN=true` lets you log in with just a name, so you can be the organizer in one
browser and a student in another. Publishing, registering, the waitlist and the door work
without Telegram. The bot, the messages and adding a second organizer need it.

To try the bot, create one with [@BotFather](https://t.me/BotFather) and copy
`.env.example` to `.env`. Set `TELEGRAM_BOT_TOKEN` and `TELEGRAM_BOT_USERNAME` in it, and
also `DEV_LOGIN=true`, because the file wins over the command line. Then run `make api` and
`make notifier`, each in a terminal of its own.

## Tests

```bash
make check                                                  # format, vet, staticcheck, tests with the race detector
cd web && npm run lint && npm run typecheck && npm test
make loadtest                                               # the rush with k6, half a minute
```

The Go tests use a real PostgreSQL and Redis, because the locks are what is being tested.
One of them is the rush itself: 500 students, 100 seats, everyone pressing twice. Another
registers, cancels and changes the seat limit at random and then checks every rule against
the tables. Telegram is a local stand-in, so the tests need no network. Every API response
is checked against [`api/openapi.yaml`](api/openapi.yaml), and the website's types are
generated from the same file.

## Deployment

Everything is prepared for one small server on AWS with Docker Compose. After the tests
pass on `main`, GitHub Actions builds the images and asks the server to run them, without
SSH and without an AWS key in GitHub. A version that doesn't start is replaced by the
previous one. The database is copied to S3 every hour. [docs/DEPLOY.md](docs/DEPLOY.md) goes
through the setup step by step, and says which parts have been tried so far.

## Limits

- **Not live yet.** The first version is complete and tested on one computer with a
  stand-in for Telegram. It has not run on AWS or been used at a real event.
- A student needs a Telegram account, and "one seat each" means one per account.
- A message can arrive twice if the notifier dies at the moment of sending, or if Telegram's
  answer gets lost. The other choice would be to lose it.
- The scanner needs a connection. There is no offline list.
- The website and the bot are in English only. All times are shown in one zone,
  `Asia/Almaty` unless you change it.
- **Where the data may live is not settled.** Kazakhstan's law wants personal data stored in
  the country, and the prepared server is in Frankfurt.

[docs/ROADMAP.md](docs/ROADMAP.md) says what has to happen before the first real event and
what could come after it. [docs/IDEA.md](docs/IDEA.md) is about the problem, what people use
today, and which beliefs the first club has to test.

## License

[MIT](LICENSE)
