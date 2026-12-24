# SeatKZ: conventions for Claude sessions

Event registration for student clubs: a website and a Telegram bot where students take a
limited number of seats. A portfolio project by a second-year student who must be able to
explain every decision in an interview.

Read [`docs/PLAN.md`](docs/PLAN.md) first. It holds the decisions and the reasons.

## How to work
- Simple, readable code over clever code. Don't add layers, options or abstractions the
  first version doesn't need.
- The stack is fixed: Go, PostgreSQL, REST, gRPC, Redis, React, TypeScript, Tailwind CSS,
  Docker, GitHub Actions, AWS. Don't swap or add a technology without asking.
- If you deviate from the plan, say so and why, and update the plan.
- Comments say why, not what. Plain words, no decoration.

## Rules that keep seats correct
- **Everything that changes who has a seat goes through `internal/booking`** and locks the
  event row first (`FOR NO KEY UPDATE`). One lock order, no deadlocks.
- Decide from values on the locked row, or from a statement that runs *after* the lock.
  Never count in the same statement that takes the lock: that count is stale.
- Students' changes also wait their turn in the program first (`waitTurn`). It keeps the rest
  of the site fast, because whoever waits for the lock holds a database connection, and it
  keeps the line in order. It never replaces the lock. The website and the bot share one
  `booking.Service`, because a second one would be a second line.
- Counters on `events` change in the same transaction as the registrations they count.
- Time comparisons use the database's clock (`now()`), not the program's. The notifier has no
  database and uses its own.
- A message to a student is a row in `notifications`, written in the same transaction as
  the change it reports. Nothing calls the notifier from inside a request.

## Contracts
- `api/openapi.yaml` and `proto/` are the source of truth. Change them first, then the
  code on both sides. `make generate` rebuilds the generated files, which are committed. It
  needs `npm ci` in `web/` first.
- API tests check every response against `openapi.yaml`.
- Clients switch on `error.code`, never on the message.

## Commands
- `podman compose up -d` (or `docker compose`): PostgreSQL on 5433, a throwaway PostgreSQL
  for tests on 5434, Redis on 6381.
- `make migrate`, then `make api` and `make notifier` in separate terminals, and
  `npm run dev` in `web/`. With `TELEGRAM_BOT_TOKEN` set the API is also the bot; the
  notifier doesn't start without it.
- `make test` runs the Go tests with the race detector. They need the containers. Each
  test creates its own database, so they run in parallel.
- `make check` is what CI runs for Go: format, vet, staticcheck, tests.
- `make loadtest` is the rush with k6, about half a minute. If you change how seats are
  given out, run it, and update `docs/LOAD_TEST.md` if the numbers move.
- In `web/`: `npm run lint`, `npm run typecheck`, `npm test`, `npm run build`.

## Commits
- Small and focused, with a clear imperative message. No AI attribution lines.
- Never commit secrets. Settings are documented in `.env.example`.
