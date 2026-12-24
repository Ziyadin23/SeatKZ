#!/usr/bin/env bash
# Writes the settings file that compose reads, from AWS Parameter Store:
#   /seatkz/config/NAME   made by Terraform
#   /seatkz/secret/NAME   typed in by you (infra/put-secrets.sh)
# Only root can read the result, and nothing is printed.
set -euo pipefail
# shellcheck source-path=SCRIPTDIR source=common.sh
. "$(dirname "$0")/common.sh"
umask 077

values=$(aws ssm get-parameters-by-path --path /seatkz --recursive --with-decryption \
  --query 'Parameters[].[Name,Value]' --output text) || die "cannot read Parameter Store"

declare -A setting
while IFS=$'\t' read -r name value; do
  [[ -n $name ]] || continue
  key=${name##*/}
  [[ $key =~ ^[A-Z][A-Z0-9_]*$ ]] || die "parameter $name: the last part must be a setting's name, such as DOMAIN"
  # The file quotes every value with ', so compose takes it as it is.
  [[ $value != *\'* && $value != *$'\n'* ]] || die "parameter $name has a quote or a line break in it"
  setting[$key]=$value
done <<<"$values"

for key in IMAGE_REGISTRY DOMAIN BACKUP_BUCKET; do
  [[ -n ${setting[$key]:-} ]] || die "/seatkz/config/$key is missing: run terraform apply"
done
for key in DB_PASSWORD TELEGRAM_BOT_TOKEN; do
  [[ -n ${setting[$key]:-} ]] || die "/seatkz/secret/$key is missing: run infra/put-secrets.sh $key"
done
# It goes into a connection URL and an SQL statement, so nothing that needs escaping.
[[ ${setting[DB_PASSWORD]} =~ ^[A-Za-z0-9]{16,}$ ]] || die "DB_PASSWORD must be 16 or more letters and digits"
if [[ -n ${setting[TELEGRAM_CLIENT_ID]:-} && -z ${setting[TELEGRAM_CLIENT_SECRET]:-} ]] ||
  [[ -z ${setting[TELEGRAM_CLIENT_ID]:-} && -n ${setting[TELEGRAM_CLIENT_SECRET]:-} ]]; then
  die "set both TELEGRAM_CLIENT_ID and TELEGRAM_CLIENT_SECRET, or neither"
fi

# HTTPS_PORT is only ever set when this is tried on a laptop.
url=https://${setting[DOMAIN]}
[[ ${setting[HTTPS_PORT]:-443} == 443 ]] || url+=:${setting[HTTPS_PORT]}
setting[PUBLIC_URL]=$url

mkdir -p "$home"
for key in "${!setting[@]}"; do
  printf "%s='%s'\n" "$key" "${setting[$key]}"
done >"$env_file.new"
mv "$env_file.new" "$env_file"
