#!/usr/bin/env bash
# restore.sh                 lists the backups
# restore.sh <name or file>  replaces the database with that backup
#
# The backup is loaded beside the live database first. Only if that works are
# they swapped, and the old one is kept under another name.
set -euo pipefail
# shellcheck source-path=SCRIPTDIR source=common.sh
. "$(dirname "$0")/common.sh"
umask 077

version=$(current_version)
[[ -n $version ]] || die "nothing is deployed yet: deploy first, then restore"
bucket=$(sed -n "s/^BACKUP_BUCKET='\(.*\)'$/\1/p" "$env_file")

if [[ $# -eq 0 ]]; then
  aws s3 ls "s3://$bucket/"
  exit 0
fi

exec 9>"$home/deploy.lock"
flock -w 600 9 || die "a deployment is running"

downloaded=
tidy() { [[ -z $downloaded ]] || rm -f "$downloaded"; }
trap tidy EXIT

dump=$1
if [[ ! -f $dump ]]; then
  downloaded=$(mktemp "$home/dump.XXXXXX")
  dump=$downloaded
  aws s3 cp --only-show-errors "s3://$bucket/$1" "$dump"
fi

db() { compose_for "$version" exec -T postgres "$@"; }
sql() { db psql -q -v ON_ERROR_STOP=1 -U seatkz -d postgres -c "$1"; }

echo "==> Loading $1"
sql "DROP DATABASE IF EXISTS seatkz_restore"
sql "CREATE DATABASE seatkz_restore"
db pg_restore --exit-on-error --no-owner -U seatkz -d seatkz_restore <"$dump"

echo "==> Swapping it in"
old=seatkz_before_$(date -u +%Y%m%d%H%M%S)
compose_for "$version" stop api bot notifier
# Whatever goes wrong from here, do not leave the site down.
trap 'compose_for "$version" up -d --wait --wait-timeout 120; tidy' EXIT
sql "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = 'seatkz' AND pid <> pg_backend_pid()" >/dev/null
# One command is one transaction: both renames happen, or neither.
sql "ALTER DATABASE seatkz RENAME TO $old; ALTER DATABASE seatkz_restore RENAME TO seatkz"
# Said now, so that it is on screen even if a later step fails.
echo "==> The database from before is kept as $old"
# The backup may be older than the newest migration.
compose_for "$version" run --rm -T migrate
compose_for "$version" up -d --wait --wait-timeout 120
trap tidy EXIT
echo "==> Restored. When you are sure, delete the old database:"
echo "    docker exec seatkzprod-postgres-1 dropdb -U seatkz $old"
