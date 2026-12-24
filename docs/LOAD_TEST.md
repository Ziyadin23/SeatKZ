# Load test

Measured in the night of 24 to 25 December 2026, with the program as it is now.

500 students press "Register" at the same moment for 100 seats, each of them twice.
**Exactly 100 get a seat, 400 get a place in line, nobody gets two and nobody gets an
error.** All of them are answered in 1.12–1.20 s, the rest of the site stays fast meanwhile, and
they are served in the order in which they reached the booking code, give or take presses less
than a millisecond apart.

## Results

The program as it is, three runs, lowest to highest:

| | |
|---|---|
| Students with a seat / in line / registered twice | 100 / 400 / 0 |
| Requests answered with an error (of 1000) | 0 |
| All 500 students have both answers | 1.12–1.20 s |
| A student's wait for both answers: median / 95th percentile | 0.83–0.91 / 1.10–1.17 s |
| Afterwards, 30 with a seat cancel while 50 more register | the first 30 in line move up, each told once |

Other people using the site, median / 95th percentile:

| Request | without the rush | during the rush |
|---|---|---|
| List of events | 1.3–1.4 / 2.0–2.2 ms | 1.1–1.5 / 3.8–4.6 ms |
| Another event's page | 1.1–1.2 / 1.8–1.9 ms | 1.1–1.2 / 1.5–5.1 ms |
| Registering for another event | 2.9–6.8 / 4.2–10.6 ms | 2.7–2.9 / 4.4–9.1 ms |

**A stalling disk spoils the speed, not the seats.** Every registration waits for the disk, and
this laptop's disk stalls now and then, for a reason not found. In the worst such run, with an
earlier version in which a second press waited for the disk too, the line outlasted the API's
limit of 10 seconds, and 158 of the 1000 requests were answered "busy". Nobody was overbooked.
On the night of these results it happened once in 38 runs: 6.8 s instead of 1.1, and no error.
A run started right after the whole test suite, with the disk still busy, took 1.8 s.

## What one run does

`make loadtest` runs [`loadtest/run.sh`](../loadtest/run.sh), in about half a minute. It
creates its own database, builds and starts the API (two of them with `APIS=2`), and then:

1. **The rush** ([`rush.js`](../loadtest/rush.js)). 500 students are logged in, each with
   two open connections. At one instant each of them presses Register twice at once.
   Meanwhile other people use the site at a steady pace: 20 requests a second each for the
   list of events, another event's page, and registering for another event.
2. **A check in SQL** ([`check_rush.sql`](../loadtest/sql/check_rush.sql), 10 checks).
3. **Cancellations** ([`cancel.js`](../loadtest/cancel.js)). On the same event, 30 students
   with a seat cancel while 50 new ones register, all at once.
4. **A second check** ([`check_cancel.sql`](../loadtest/sql/check_cancel.sql), 16 checks).

The checks read the tables. They don't trust what the API answered. One FAIL fails the run.

## Setup

| | |
|---|---|
| Machine | A laptop on mains power: AMD Ryzen 7 5800H (8 cores, 16 threads), 16 GB RAM, NVMe SSD with btrfs, Fedora 44, rootless Podman 5.8, `performance` governor |
| PostgreSQL | 17.11, the container from `compose.yml`, `fsync` and `synchronous_commit` on, reached through Podman's port forwarder |
| API | `go build` (Go 1.26), default settings (20 database connections, log level info) plus `DEV_LOGIN=true` so that 500 students can log in. No HTTPS and no Caddy in front |
| Load | [k6](https://k6.io) 2.4.0 in a container on the same machine |
| Notifier and bot | not running, so messages stay in the table |

One laptop ran everything, the load generator too. The differences matter more than the times
themselves. A range is the lowest and highest of three runs unless said otherwise, made in
rounds, one of each kind per round, so that a slow moment would not hit only one kind.

"Without the rush" is the 5 seconds before it, 100 requests of each kind. "During" is every
request under way while it lasted, about 25 of each. Registering for another event is faster
during the rush, at least partly because a rested disk is slower: the same single insert took
2.1–3.4 ms when sent 20 times a second, and 1.0–1.1 ms nonstop.

## What limited it, and what changed

**What was seen.** At first every student waited for the lock inside PostgreSQL. Nothing
failed, but while one event was being rushed the whole site stood still: a list of events
that takes 1.4 ms took half a second.

**Why.** Registrations for one event happen one at a time, on purpose: each locks the event's
row, and that is what keeps 100 seats at 100. But a request that waits for the lock holds a
database connection, and the API has 20. In an earlier measurement 19 of them were waiting for
it during the rush (median, `pg_stat_activity` every 20 ms), so any other page stood behind the
whole queue. The machine was mostly idle: the API used 0.2–0.3 of 16 cores.

**Tried: more connections.** With 50 instead of 20 the rush took 1.30–1.39 s instead of
1.10–1.17, and the list of events 0.60–0.68 s instead of 0.51–0.54. There are still far more
students than connections.

**Tried: at most half of the connections for changes to seats**
([`shared-limit.patch`](../loadtest/patches/shared-limit.patch)). The list was fast again,
1.5–1.7 ms. But registering for *another* event still took 0.53–0.62 s, because it stood in the
same line as the rush.

**Chosen: each event has its own line, in the program.** `waitTurn` in `internal/booking` lets
one registration or cancellation per event go to the database at a time. The others wait in Go,
holding no connection. The row lock still keeps the seats right. The line only decides where
students wait, and in which order, so a second copy of the API, with lines of its own, stays
correct. Organizers' changes don't wait in it. Events whose ids start with the same byte share
a line (1 chance in 256).

**Also: a second press costs next to nothing.** Locking a row counts as a write, so even a press
that only finds "already registered" waited for the disk at its COMMIT, with the lock held. Now
such a transaction is rolled back, which doesn't wait. 300 of them one after another took
0.66 s with COMMIT and 0.02 s with ROLLBACK. Half of the presses in this rush are repeats.

**Before and after.** Before is `PATCHES="no-turns"`: everyone waits at the database. The rush
itself takes as long as it did. What changed is everyone else.

| | before | after |
|---|---|---|
| All 500 done | 1.10–1.17 s | 1.12–1.20 s |
| List of events during the rush, median / 95th | 0.51–0.54 / 0.99–1.05 s | 1.1–1.5 / 3.8–4.6 ms |
| Another event's page | 0.51–0.56 / 0.98–1.05 s | 1.1–1.2 / 1.5–5.1 ms |
| Registering for another event | 0.52–0.62 / 0.99–1.05 s | 2.7–2.9 / 4.4–9.1 ms |
| Passed by one who arrived later, of 500 (`timing`) | 90–150 | 0–2 |
| Most who got ahead of one student | 7–29 | 0–2 |

**Why one at a time.** With two, the next is already at the lock when it is released, and the
rush takes about 0.2 s less: 0.92–1.00 s instead of 1.13–1.22 (`timing`, three and five runs).
The price is order, because the two race to the lock and the later one can win. That is rare:
in eight earlier runs with two, 1.8 of the 500 were passed on average, in eleven with one 0.5,
and in the runs of this night there was no difference. One was chosen because then the line
alone decides the order, which is also simple to explain.

## Without the protection

The same run against patched copies of the program and the database, three runs each.
The patches are in [`loadtest/patches/`](../loadtest/patches). The repository is never
patched.

| | As it is | Two copies, no lock, no constraints | No turns, no lock, constraints kept | No turns, no lock, no constraints |
|---|---|---|---|---|
| Seats given (100 exist) | 100 | **101** | 100 | **119** |
| Students registered twice | 0 | 0 | 0 | **31–42** |
| Requests answered with an error (of 1000) | 0 | 0 | **61–101** | 0 |
| Students left with nothing | 0 | 0 | 0–2 | 0 |
| Cancellations that worked (of 30) | 30 | **22–25** | **3–4** | **4–7** |

- **Two copies of the API with the lock** (`APIS=2`) pass every check. Each has its own lines,
  and only the lock is common to them.
- **One program without the lock and the constraints passes every check too.** So a run like
  that proves nothing: the line in the program looks like a lock until a second copy runs.
- **Only about one seat too many with two copies**, because only two requests can collide, one
  from each. Nobody registered twice, because here both presses of a student go to the same
  copy.
- **Why 119.** Without turns, 20 connections means 20 requests inside a transaction at once:
  one takes the last seat and 19 more still think it is free.
- **The constraints keep the data right, but not the students.** The database refuses the
  101st seat and the second registration, and each refusal is a request answered "something
  went wrong".
- **Cancelling breaks too.** Cancellations that run together pick the same first person in
  line. The unique key on the message lets one through and rolls back the others. ("No
  constraints" removes the two counter checks and the one-registration-per-student index,
  not that key.)

These runs also show that the checks can fail.

## Fairness

A place in line is a `queue_number`, given out under the event's lock. So the waitlist
itself is exact: a free seat always goes to the lowest number. The question is whether the
numbers follow the order in which students arrived. `PATCHES=timing` logs when each
registration arrived in `Register` and when it got the lock, and the two orders are
compared for the press that registered the student.

Inside one program the lock is given in the order in which students joined the line, so nobody
is passed while waiting. Counted from arrival in `Register`, 0 to 2 of the 500 were passed in
five runs, by presses that came almost together with theirs (less than 0.5 ms later wherever it
was looked at): the clock is read just before a request joins the line, and in between another
can get in first.

**The website and the bot stand in the same line.** 400 students were waiting on the website
when 40 more pressed Register in the bot (a stand-in for Telegram, three runs). The 40 were
served as numbers 401 to 440. When the bot was still a program of its own, with a line of its
own, they were served as numbers 2 to 80, and all 40 got one of the 100 seats.

This does not cover:

- **The way to the program.** Each request first looks up its session, which needs a
  connection. A press in the bot travels through Telegram's servers and is taken up together
  with others. So when 60 students pressed on the website and 60 in the bot at the same
  instant, for 20 seats, those in the bot got none, in five runs out of five.
- **Two copies of the API.** Each has lines of its own, so a student in one is not ordered
  against a student in the other.
- **A promise.** Go serves waiting senders in the order they came, but the language does not
  promise it.

## A rush in the bot

500 students press Register in the bot at the same moment, with a stand-in for Telegram
(three runs):

| | |
|---|---|
| With a seat / in line / twice | 100 / 400 / 0 |
| All 500 decided | 0.96–1.02 s |
| All 500 had been told the outcome in the answer to their press | 0.95–1.02 s |
| The last of 600 messages and edits went out | 24 s |
| List of events meanwhile, median / 95th | 0.8–0.9 / 37–46 ms |

The messages take that long on purpose: Telegram accepts about 30 a second from one bot, and
ours sends 25.

## With the login

Course enrollment at Stanford once broke down at the login:
[a backlog of login attempts](https://stanforddaily.com/2022/01/31/why-does-axess-crash-during-course-enrollment/)
that only refreshing the servers cleared. So here 500 students who aren't logged in open the
event at the same moment, log in and press Register. This runs on the production containers,
over HTTPS and through Caddy, with a stand-in for Telegram that agrees at once (three runs):

| | |
|---|---|
| With a seat / in line / twice | 100 / 400 / 0 |
| Requests answered with an error | 0 |
| All 500 logged in | 0.87–0.90 s |
| All 500 registered | 1.56–1.59 s |
| List of events meanwhile, median / 95th | 2–3 ms / 0.25–0.36 s |

## Reproduce

Needs Go and Podman or Docker. PostgreSQL from `compose.yml` is started if nothing listens
on port 5433. The patched copies need `git`. Runs with the lock removed end in FAIL, which
is the point.

```bash
make loadtest                                                # the program as it is
PATCHES="timing" loadtest/run.sh                             # where the time goes, and fairness
APIS=2 loadtest/run.sh                                       # two copies on one database
APIS=2 PATCHES="no-lock no-constraints" loadtest/run.sh      # what the lock is for
PATCHES="no-lock no-constraints" loadtest/run.sh             # one copy: passes all the same
PATCHES="no-turns" loadtest/run.sh                           # before: everyone waits at the database
PATCHES="no-turns timing" loadtest/run.sh
PATCHES="no-turns" MAX_CONNS=50 loadtest/run.sh              # more connections
PATCHES="no-turns shared-limit" loadtest/run.sh              # half of the connections for seat changes
PATCHES="no-turns no-lock" loadtest/run.sh                   # no lock, constraints kept
PATCHES="no-turns no-lock no-constraints" loadtest/run.sh    # no lock, no constraints
```

How many go to the database at a time is the `1` in `make(chan struct{}, 1)` in
`booking.New`. The runs with the bot and with the login were made with small programs that
aren't part of the repository. That both doors share one line is also a test: `cmd/api/main_test.go`.

To see what the database connections are doing, run this in a second terminal during the
rush, and stop it with Ctrl-C. `Lock` in the first column means waiting for another
transaction.

```bash
echo "SELECT wait_event_type, wait_event, state, count(*) FROM pg_stat_activity
      WHERE datname LIKE 'seatkz_load%' GROUP BY 1, 2, 3 ORDER BY 4 DESC \watch 0.1" |
  podman compose exec -T postgres psql -U seatkz
```

## What wasn't tested

- **Many events rushed at once.** Each event has a line of its own, so about twenty would
  fill all 20 connections again.
- **A small server.** The production server is much smaller than this laptop, and it was
  not measured. One hint: on GitHub's machines (four processors, all Go tests at once, with
  the race detector) the same rush twice took longer than the API's limit of 10 seconds.
  222 and 282 of the 1000 presses were answered "busy", and still exactly 100 seats were
  given. The website repeats such a press by itself.
- **A real network, and the real Telegram.** All 500 pressed within 20 ms of each other.
  Real students are on phones and arrive more spread out.
- **A busy machine.** Before the turns, a run with the processor busy elsewhere got "busy,
  try again" at the API's 10 s limit; nobody was overbooked. It was not repeated with the
  turns.
- Docker and systems other than Linux, running for hours, and sending messages while a rush
  is on (the notifier was off).
