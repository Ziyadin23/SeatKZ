#!/usr/bin/env bash
# The load test: 500 students press Register at once for 100 seats, then 30 cancel
# while 50 more register. docs/LOAD_TEST.md explains it and has the results.
#
# Needs Go, and Podman or Docker (and git for PATCHES). It uses the PostgreSQL of
# compose.yml, in a database of its own that it drops at the end.
#
#   loadtest/run.sh                                   the program as it is
#   PATCHES="no-lock no-constraints" loadtest/run.sh  a temporary copy, patched
#   MAX_CONNS=50 loadtest/run.sh                      DATABASE_MAX_CONNS (default 20)
#   APIS=2 loadtest/run.sh                            two API processes, students shared out
#
# It prints PASS and exits 0 only if every check passed.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
root=$(dirname "$here")
engine=$(command -v podman || command -v docker) || { echo "needs Podman or Docker" >&2; exit 2; }
k6_image=docker.io/grafana/k6:2.4.0 # pinned, so that the test can be repeated
run=seatkz_load_$$ # this run's database, and the start of its containers' names
server=postgres://seatkz:seatkz@127.0.0.1:5433
work=$(mktemp -d)
log=$here/results/api.log
apis=${APIS:-1} # API processes on the one database, as two copies of the program would be
api_pids=()
db_created=
failed=0

# psql from the PostgreSQL image, so that none has to be installed.
sql() {
  local database=$1
  shift
  "$engine" run --rm -i --network host --name "${run}_psql_$RANDOM" docker.io/library/postgres:17-alpine \
    psql -X -q -v ON_ERROR_STOP=1 -d "$server/$database" "$@"
}

# Runs on the way out, also after an error or Ctrl-C.
# shellcheck disable=SC2329 # the trap below calls it
cleanup() {
  set +e
  "$engine" rm -f "${run}_k6" >/dev/null 2>&1
  if ((${#api_pids[@]})); then
    kill "${api_pids[@]}" 2>/dev/null
    wait "${api_pids[@]}"
  fi
  # Only a database that this run created.
  [[ -n $db_created ]] && sql postgres -c "DROP DATABASE $run WITH (FORCE)" </dev/null
  rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

# k6 SCRIPT [-e NAME=value ...]: runs it against the APIs. Measurements go to $work.
k6() {
  local script=$1 code=0
  shift
  # No container log: its measurements would fill the system's journal, on the database's disk.
  "$engine" run --rm --log-driver none --network host --name "${run}_k6" -v "$here:/scripts:ro,z" -e "API_URLS=$urls" "$@" \
    "$k6_image" run --quiet --summary-mode disabled --log-format raw --out json "/scripts/$script" \
    >"$work/k6.json" 2>"$work/k6.log" || code=$?
  if ((code)); then
    tail -n 5 "$work/k6.log"
    # 99: k6 ran to the end, but something in the script's checks or limits wasn't so.
    ((code == 99)) || exit 2
    sed -n '/"metric":"checks".*"value":0[,}]/s/.*"check":"\([^"]*\)".*/k6: not true: \1/p' "$work/k6.json" |
      sort | uniq -c
    failed=1
  fi
}

# check NAME: prints what sql/NAME.sql found in the tables. A FAIL fails the run.
check() {
  local table
  table=$(sql "$run" -v event="$event" -f - <"$here/sql/$1.sql")
  echo "$table"
  if [[ $table == *FAIL* ]]; then failed=1; fi
}

# --- Start: PostgreSQL, the program, a database, the API --------------------------

# Start compose.yml's PostgreSQL only if nothing is there: a running one is left alone.
if ! (exec 3<>/dev/tcp/127.0.0.1/5433) 2>/dev/null; then
  "$engine" compose -f "$root/compose.yml" up -d postgres
fi
for _ in {1..30}; do
  sql postgres -c 'SELECT 1' </dev/null >/dev/null 2>&1 && break
  sleep 1
done

src=$root
if [[ -n ${PATCHES:-} ]]; then
  # A patched program is built from a copy. The repository is never changed.
  src=$work/copy
  mkdir "$src"
  cp -R "$root"/{go.mod,go.sum,cmd,internal,migrations} "$src"
  for name in $PATCHES; do
    # The ceiling stops git from taking a directory further up for the repository.
    GIT_CEILING_DIRECTORIES=$work git -C "$src" apply "$here/patches/$name.patch"
  done
fi
(cd "$src" && go build -o "$work/" ./cmd/api ./cmd/migrate)

sql postgres -c "CREATE DATABASE $run" </dev/null
db_created=1
env -i DATABASE_URL="$server/$run" "$work/migrate" >/dev/null
sql "$run" -c 'CREATE SCHEMA loadtest' -c 'CREATE TABLE loadtest.points (line jsonb)' \
  -c 'CREATE TABLE loadtest.timing (line text)' </dev/null

# The default settings, plus the development login that lets 500 students in.
# Port 0 is any free port. Nothing listens on port 1, so no message is sent.
# env -i keeps the settings of a developer's .env out of the measurement.
mkdir -p "$here/results"
: >"$log" # every API appends to it
for ((i = 0; i < apis; i++)); do
  env -i API_ADDR=127.0.0.1:0 DATABASE_URL="$server/$run" DATABASE_MAX_CONNS="${MAX_CONNS:-20}" \
    DEV_LOGIN=true NOTIFIER_ADDR=127.0.0.1:1 "$work/api" >>"$log" 2>&1 &
  api_pids+=($!)
done

for _ in {1..100}; do
  (($(grep -c msg=listening "$log") < apis)) || break
  sleep 0.1
done
(($(grep -c msg=listening "$log") == apis)) || { cat "$log"; exit 2; }
urls=$(sed -n 's|.*msg=listening addr=\([^ ]*\).*|http://\1|p' "$log" | paste -sd, -)

# --- The rush ---------------------------------------------------------------------

echo "${PATCHES:+PATCHED COPY ($PATCHES). }API processes: $apis, DATABASE_MAX_CONNS=${MAX_CONNS:-20} each"
echo
echo "== 500 students press Register at once, twice each, for 100 seats"
k6 rush.js
# Keep k6's own measurements (lt_...), and load them for report.sql.
grep '^{"metric":"lt_' "$work/k6.json" |
  sql "$run" -c "\\copy loadtest.points from pstdin with (format csv, quote e'\\x01', delimiter e'\\x02')"
event=$(sql "$run" -At -c "SELECT id FROM events WHERE title = 'The rush'" </dev/null)

check check_rush
sql "$run" -f - <"$here/sql/report.sql"
# Only PATCHES="timing" makes the API write such lines. Each API counts from its own
# start, so with two of them the moments can't be compared.
if ((apis == 1)) && grep 'msg="seat timing"' "$log" >"$work/timing.log"; then
  sql "$run" -c '\copy loadtest.timing from pstdin' <"$work/timing.log"
  sql "$run" -v event="$event" -f - <"$here/sql/timing.sql"
fi

# --- The cancellations ------------------------------------------------------------

echo
echo "== 30 students with a seat cancel while 50 new ones register, at once"
cancellers=$(sql "$run" -At -v event="$event" -f - <"$here/sql/snapshot.sql")
k6 cancel.js -e CANCELLERS="$cancellers" -e RUSH_EVENT="$event"
check check_cancel

echo
if ((failed)); then
  echo "FAIL (the API's log: $log)"
else
  echo "PASS: every check passed"
fi
exit "$failed"
