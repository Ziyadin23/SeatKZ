#!/usr/bin/env bash
# Dumps the database and copies the dump to S3. A systemd timer runs this every
# hour; S3 deletes dumps after 14 days.
set -euo pipefail
# shellcheck source-path=SCRIPTDIR source=common.sh
. "$(dirname "$0")/common.sh"
umask 077

version=$(current_version)
[[ -n $version ]] || die "nothing is deployed yet"
bucket=$(sed -n "s/^BACKUP_BUCKET='\(.*\)'$/\1/p" "$env_file")
[[ -n $bucket ]] || die "BACKUP_BUCKET is not set"

dump=$(mktemp "$home/dump.XXXXXX")
trap 'rm -f "$dump"' EXIT
compose_for "$version" exec -T postgres pg_dump --format=custom -U seatkz seatkz >"$dump"
# A dump that cannot even be listed cannot be restored.
compose_for "$version" exec -T postgres pg_restore --list <"$dump" >/dev/null

name=seatkz-$(date -u +%Y%m%dT%H%M%SZ).dump
aws s3 cp --only-show-errors "$dump" "s3://$bucket/$name"
# An alarm sends an email when this number stops arriving, whatever the reason:
# a failed dump, a failed upload, a stopped timer or a dead server.
aws cloudwatch put-metric-data --namespace SeatKZ --metric-name BackupSucceeded --value 1
echo "backup: $name, $(stat -c %s "$dump") bytes"
