# Load test

Measured on 2026-12-24.

500 students press "Register" at the same moment for 100 seats, each of them twice.
**Exactly 100 get a seat, 400 get a place in line, nobody gets two and nobody gets an
error.** All of them are answered in under 2 seconds, the rest of the site stays fast
meanwhile, and they are served in the order they arrived, give or take presses less than
half a millisecond apart. A stalling disk can spoil the speed, not the seats.

## Results

The program as it is, three runs, lowest to highest:

| | |
|---|---|
| Students with a seat / in line / registered twice | 100 / 400 / 0 |
| Requests answered with an error (of 1000) | 0 (but see the [slow disk](#how-to-read-the-numbers)) |
| All 500 students have both answers | 1.6–1.7 s |
| A student's wait for both answers: median / 95th percentile | 1.1–1.2 s / 1.5–1.6 s |
| Afterwards, 30 with a seat cancel while 50 more register | the first 30 in line move up, each told once |

Other people using the site, median / 95th percentile:

| Request | without the rush | during the rush |
|---|---|---|
| List of events | 1.3–1.4 / 2 ms | 1.5 / 3–11 ms |
| Another event's page | 1.1–1.2 / 2 ms | 1.2 / 3–9 ms |
| Registering for another event | 6–7 / 10–11 ms | 2.7–2.9 / 5–11 ms |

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
| API | `go build` (Go 1.26), default settings (20 database connections, log level info) plus `DEV_LOGIN=true` so that 500 students can log in |
| Load | [k6](https://k6.io) 2.4.0 in a container on the same machine |
| Notifier | not running, so messages stay in the table |

## How to read the numbers

- One laptop ran everything, the load generator too. The differences matter more than the
  times themselves.
- A range is the lowest and highest of three runs unless said otherwise. Runs were made in
  rounds, one of each kind per round, so that a slow moment would not hit only one kind.
  The runs of the first version and of the alternatives are from earlier the same day.
- "Without the rush" is the 5 seconds before it, 100 requests of each kind. "During" is
  every request under way while it lasted, about 30 of each.
- In the program as it is, registering for another event is slower without the rush than
  during it. Why was not checked.
- **A slow disk shows.** This laptop's disk stalls now and then, for a reason not found,
  and every registration waits for it. One run with two at a time took 4.0 s instead of
  1.5, one without turns 9.8 s. In the worst, with the program as it is, the lock was held
  9.5 ms instead of 1.4, the line of 1000 requests outlasted the API's 10 s limit, and 158
  were answered "busy". Nobody was overbooked. Times of such runs are not in the ranges.

## What limited it, and what changed

**What was seen.** At first every student waited for the lock inside PostgreSQL. Nothing
failed, but while one event was being rushed the whole site stood still: a list of events
that takes 1.4 ms took 0.7–0.8 s.

**Why.** Registrations for one event happen one at a time, on purpose: each locks the
event's row, and that is what keeps 100 seats at 100. But a request that waits for the
lock holds a database connection, and the API has 20.

| During the rush, in that first version (three runs made for this) | |
|---|---|
| Database connections waiting for a lock (`pg_stat_activity`, every 20 ms) | 19 of 20 (median) |
| Processor cores in use, of 16 | API 0.2–0.3; the whole machine, PostgreSQL and k6 included, about 2 |
| Time the lock is held, median | 1.4–1.6 ms for a new registration, 1.1–1.2 ms for a repeat press |

The machine is mostly idle. 500 registrations and 500 repeats, one after another, hold the
lock for about 1.3 s in all, which is most of the rush. Any other page needs a connection
too, to find the session and then to read, so it waits behind the whole queue.

More than half of the time the lock is held goes to waiting for the disk. With
`synchronous_commit=off` (one run) it was 0.5 and 0.2 ms, and the rush took 0.7 s. That
setting can lose the last commits in a crash, so it was only a measurement. A repeat press
changes nothing but waits for the disk too, because locking a row counts as a write.

**More connections don't help.** There are still far more students than connections.

| In that first version | 20 connections | 50 connections |
|---|---|---|
| All 500 done | 1.5–1.6 s | 1.7–2.2 s |
| List of events during the rush, median | 0.7–0.8 s | 0.8–0.9 s |

**Tried: changes to seats may use only half of the connections**
([`shared-limit.patch`](../loadtest/patches/shared-limit.patch), one run). The list of
events was fast again (1.5 ms median). But registering for *another* event still took
0.76 s: it stood in the same line as the rush.

**Chosen: each event has its own line, in the program.** `waitTurn` in `internal/booking`
lets one registration or cancellation per event go to the database at a time. The others
wait in Go, holding no connection.

- The row lock still keeps the seats right. The line only decides where students wait, and
  in which order, so the API and the bot, each with lines of its own, stay correct.
- Organizers' changes don't wait in it. Events whose ids start with the same byte share a
  line (1 chance in 256).

**Why one at a time.** With two, the next is already on its way when the lock is released,
which ends the rush about 0.2 s sooner. But the two race to the lock, and the later one can
win. All runs with `timing`:

| At a time | 1 | 2 | 4 |
|---|---|---|---|
| Runs | 11 | 8 | 3 |
| All 500 done | 1.5–1.9 s | 1.3–1.6 s | 1.4–1.9 s |
| A student's wait, median | 1.1–1.2 s | 0.9–1.1 s | 0.9–1.6 s |
| Passed by one who arrived later, of 500: average (range) | 0.5 (0–4) | 1.8 (0–4) | 5.3 (3–8) |
| Most who got ahead of one student | 0–5 | 0–4 | 2–6 |

The difference between one and two is small: a few students in 500. One was chosen because
then the line itself passes nobody, which is also simple to explain.

**Before and after**, three runs each unless said. Before is `PATCHES="no-turns"`. The rush
itself takes no less time; what changed is everyone else.

| | before | after |
|---|---|---|
| All 500 done | 1.5–1.6 s | 1.6–1.7 s |
| List of events during the rush, median / 95th | 0.69–0.77 / 1.4–1.5 s | 1.5 / 3–11 ms |
| Another event's page | 0.69–0.77 / 1.4–1.5 s | 1.2 / 3–9 ms |
| Registering for another event | 0.72–0.78 / 1.4–1.5 s | 2.7–2.9 / 5–11 ms |
| Connections waiting for a lock | 19 | 0 |
| Processor cores in use: API / whole machine | 0.2–0.3 / about 2 | 0.2–0.3 / 1.5–1.8 |
| Passed by one who arrived later, of 500 (`timing`; after: 11 runs) | 52–100 | 0–4 |
| Most who got ahead of one student | 5–13 | 0–5 |
| Of the first 100 to arrive, left without a seat | 0–1 | 0 |

## Without the protection

The same run against patched copies of the program and the database, three runs each.
The patches are in [`loadtest/patches/`](../loadtest/patches). The repository is never
patched.

| | As it is | Two programs, no lock, no constraints | No turns, no lock, constraints kept | No turns, no lock, no constraints |
|---|---|---|---|---|
| Seats given (100 exist) | 100 | **101** | 100 | **119** |
| Students registered twice | 0 | 0 | 0 | **40–96** |
| Requests answered with an error (of 1000) | 0 | 0 | **48–73** | 0 |
| Students left with nothing | 0 | 0 | 0–1 | 0 |
| Cancellations that worked (of 30) | 30 | **19–22** | **4–6** | **4–6** |

- **Two programs with the lock** (`APIS=2`) pass every check. They stand for the website
  and the bot, or for two copies of the API: each has its own line, and only the lock is
  common to them.
- **One program without the lock and the constraints passes every check too.** So a run
  like that proves nothing: the line in the program looks like a lock until a second
  program runs.
- **Only one seat too many with two programs**, because only two requests can collide, one
  from each. Nobody registered twice, because here both presses of a student go to the same
  program.
- **Why 119.** Without turns, 20 connections means 20 requests inside a transaction at
  once: one takes the last seat and 19 more still think it is free.
- **The constraints keep the data right, but not the students.** The database refuses the
  101st seat and the second registration. Each refusal is a student who sees "something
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

Inside one program the lock is given in the order in which students joined the line, so
nobody is passed while waiting. Counted from arrival in `Register` it is first come, first
served except for presses that came almost together: in eleven runs 0 to 4 of the 500 were
passed (6 in the run without the disk wait), each by someone who had arrived less than
0.5 ms later. The clock is read just before the request joins the line, and in between
another can get in first.

This does not cover:

- **The order in which requests reached the program.** Each one first looks up its
  session, which needs a connection, and that happens before `Register`.
- **The website and the bot side by side.** Each process has its own lines, so a student
  in one is not ordered against a student in the other.
- **A promise.** Go serves waiting senders in the order they came, but the language does
  not promise it.

## Reproduce

Needs Go and Podman or Docker. PostgreSQL from `compose.yml` is started if nothing listens
on port 5433. The patched copies need `git`. Runs with the lock removed end in FAIL, which
is the point.

```bash
make loadtest                                                # the program as it is
PATCHES="timing" loadtest/run.sh                             # where the time goes, and fairness
APIS=2 loadtest/run.sh                                       # two programs on one database
APIS=2 PATCHES="no-lock no-constraints" loadtest/run.sh      # what the lock is for
PATCHES="no-lock no-constraints" loadtest/run.sh             # one program: passes all the same
PATCHES="no-turns" loadtest/run.sh                           # before: everyone waits at the database
PATCHES="no-turns timing" loadtest/run.sh
PATCHES="no-turns" MAX_CONNS=50 loadtest/run.sh              # more connections
PATCHES="no-turns shared-limit" loadtest/run.sh              # half of the connections for seat changes
PATCHES="no-turns no-lock" loadtest/run.sh                   # no lock, constraints kept
PATCHES="no-turns no-lock no-constraints" loadtest/run.sh    # no lock, no constraints
```

How many go to the database at a time is the `1` in `make(chan struct{}, 1)` in
`booking.New`.

To see what the database connections are doing, run this in a second terminal during the
rush, and stop it with Ctrl-C. `Lock` in the first column means waiting for another
transaction. `top` shows the processor.

```bash
echo "SELECT wait_event_type, wait_event, state, count(*) FROM pg_stat_activity
      WHERE datname LIKE 'seatkz_load%' GROUP BY 1, 2, 3 ORDER BY 4 DESC \watch 0.1" |
  podman compose exec -T postgres psql -U seatkz
```

For the run without waiting for the disk, add `?synchronous_commit=off` to the API's
`DATABASE_URL` in `run.sh`.

## What wasn't tested

- **Many events rushed at once.** Each event has a line of its own, so about twenty would
  fill all 20 connections again.
- **A small server.** The production server is much smaller than this laptop, and it was
  not measured.
- **A real network.** All 500 pressed within 45 ms of each other. Real students are on
  phones and arrive more spread out.
- **A busy machine.** Before the turns, a run with the processor busy elsewhere got "busy,
  try again" at the API's 10 s limit; nobody was overbooked. It was not repeated with the
  turns.
- **The Telegram bot** under this load. It uses the same booking code, but the load came
  through the website's API only.
- Docker and systems other than Linux, running for hours, and sending messages (the
  notifier was off).
