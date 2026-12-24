#!/usr/bin/env bash
# Puts one version of SeatKZ on this server:  deploy.sh <commit>
#
# The version's compose.yml and scripts are already in releases/<commit>. It
# fetches the images, migrates the database while the old version still serves,
# starts everything, and checks the site. If that fails, it starts the previous
# version again. Running it twice for the same commit does no harm.
#
# Migrations are not undone by going back: see docs/DEPLOY.md.
set -euo pipefail
# shellcheck source-path=SCRIPTDIR source=common.sh
. "$(dirname "$0")/common.sh"

version=${1:?usage: deploy.sh <commit>}
[[ $version =~ ^[0-9a-f]{40}$ ]] || die "not a full commit id: $version"
[[ -f $home/releases/$version/compose.yml ]] || die "there is no $home/releases/$version"
umask 077

# One deployment at a time, whoever started it.
exec 9>"$home/deploy.lock"
flock -w 600 9 || die "another deployment is still running"

previous=$(current_version)

# Whether the containers of a version are all there, running, and not restarting.
# A program that crashes at start is "running" for a moment between restarts.
stays_up() {
  local expected ids before after
  expected=$(compose_for "$1" config --services | wc -l) || return 1
  ids=$(compose_for "$1" ps -q) || return 1
  [[ $(wc -w <<<"$ids") -eq $expected ]] || return 1
  # shellcheck disable=SC2086 # one argument for each id
  before=$(docker inspect -f '{{.Name}} {{.State.Status}} {{.RestartCount}}' $ids) || return 1
  sleep "${SETTLE_SECONDS:-10}"
  # shellcheck disable=SC2086
  after=$(docker inspect -f '{{.Name}} {{.State.Status}} {{.RestartCount}}' $ids) || return 1
  [[ $before == "$after" ]] && ! grep -qv ' running ' <<<"$after"
}

# Asks Caddy on this machine for the page and for the API, with the real name, so
# the certificate is checked too. The first certificate can take a minute.
site_answers() {
  local domain port attempt
  domain=$(sed -n "s/^DOMAIN='\(.*\)'$/\1/p" "$env_file")
  port=$(sed -n "s/^HTTPS_PORT='\(.*\)'$/\1/p" "$env_file")
  port=${port:-443}
  for attempt in $(seq 1 "${SITE_ATTEMPTS:-30}"); do
    if curl -fsS -m 10 -o /dev/null --resolve "$domain:$port:127.0.0.1" "https://$domain:$port/" &&
      curl -fsS -m 10 -o /dev/null --resolve "$domain:$port:127.0.0.1" "https://$domain:$port/api/v1/config"; then
      return 0
    fi
    sleep 3
  done 2>/dev/null
  echo "https://$domain does not answer after $attempt tries: check the DNS record, then the logs of web and api"
  return 1
}

# The programs first, while Caddy keeps serving and holds requests for the API.
# Caddy goes second and alone, so its restart takes a moment and nothing longer.
start() {
  echo "==> Starting $1"
  compose_for "$1" up -d --wait --wait-timeout 120 api bot notifier &&
    compose_for "$1" up -d --wait --wait-timeout 120 --remove-orphans &&
    stays_up "$1" &&
    site_answers
}

# The database image only reads its password setting when it creates the database,
# so a changed password has to be set here. It goes in through a pipe, not an
# argument, where other programs could see it.
set_database_password() {
  local password
  password=$(sed -n "s/^DB_PASSWORD='\(.*\)'$/\1/p" "$env_file")
  printf "ALTER ROLE seatkz PASSWORD '%s';\n" "$password" |
    compose_for "$version" exec -T postgres psql -q -v ON_ERROR_STOP=1 -U seatkz -d seatkz
}

# set -e does not apply inside a function used in "if", so chain with &&.
bring_up_new() {
  echo "==> Starting the database" &&
    compose_for "$version" up -d --wait --wait-timeout 120 postgres redis &&
    set_database_password &&
    echo "==> Migrating" &&
    compose_for "$version" run --rm -T migrate &&
    start "$version"
}

# Old versions, to keep the disk from filling up. The registry still has them.
tidy_up() {
  local dir name registry
  registry=$(sed -n "s/^IMAGE_REGISTRY='\(.*\)'$/\1/p" "$env_file")
  for dir in "$home"/releases/*/; do
    name=$(basename "$dir")
    [[ $name == "$version" || $name == "$previous" ]] && continue
    rm -rf "${home:?}/releases/$name"
    docker image rm "$registry/seatkz-server:$name" "$registry/seatkz-web:$name" >/dev/null 2>&1 || true
  done
}

bash "$(dirname "$0")/settings.sh"

echo "==> Fetching the images of $version"
compose_for "$version" --profile tools pull --quiet web api bot notifier migrate ||
  die "could not fetch the images; nothing was changed"

if bring_up_new; then
  ln -sfn "releases/$version" "$home/current"
  tidy_up
  echo "==> $version is live"
  exit 0
fi

# The output of this script can end up in public CI logs, so it shows which
# containers failed and keeps what they logged on the server.
compose_for "$version" ps --all --format '{{.Service}}: {{.Status}}' || true
compose_for "$version" logs --no-color --tail 200 >"$home/failed-$version.log" 2>&1 || true
echo "==> $version FAILED. Its logs are on the server in $home/failed-$version.log"

if [[ -z $previous || $previous == "$version" || ! -f $home/releases/$previous/compose.yml ]]; then
  die "there is no other version to go back to"
fi
echo "==> Going back to $previous"
if start "$previous"; then
  die "$version did not work; $previous is serving again"
fi
die "$previous does not start either; look at the server now"
