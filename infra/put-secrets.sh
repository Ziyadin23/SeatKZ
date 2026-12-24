#!/usr/bin/env bash
# Stores SeatKZ's secrets in AWS Parameter Store, encrypted. Run it on your own
# computer, logged in to AWS.
#
#   infra/put-secrets.sh                      asks for each one
#   infra/put-secrets.sh TELEGRAM_BOT_TOKEN   replaces one
#
# What you type is not shown, is not written to a file and is never an argument of
# a program, so it stays out of the shell history and the process list.
set -euo pipefail
region=${AWS_REGION:-eu-central-1}

put() { # NAME, with the value on standard input
  aws ssm put-parameter --region "$region" --name "/seatkz/secret/$1" \
    --type SecureString --overwrite --value file:///dev/stdin >/dev/null
  echo "stored $1"
}

random_password() {
  openssl rand -hex 24 | tr -d '\n' | put DB_PASSWORD
}

ask() {
  local value
  read -rsp "$1 (Enter to leave it as it is): " value
  echo >&2
  if [[ -n $value ]]; then printf '%s' "$value" | put "$1"; fi
}

if [[ $# -eq 0 ]]; then
  # The database password is only ever made by the computer, and kept once made.
  if aws ssm get-parameter --region "$region" --name /seatkz/secret/DB_PASSWORD >/dev/null 2>&1; then
    echo "DB_PASSWORD exists; to make a new one: $0 DB_PASSWORD"
  else
    random_password
  fi
  set -- TELEGRAM_BOT_TOKEN TELEGRAM_CLIENT_ID TELEGRAM_CLIENT_SECRET
fi

for name in "$@"; do
  case $name in
    DB_PASSWORD) random_password ;;
    TELEGRAM_BOT_TOKEN | TELEGRAM_CLIENT_ID | TELEGRAM_CLIENT_SECRET) ask "$name" ;;
    *)
      echo "unknown secret: $name" >&2
      exit 1
      ;;
  esac
done
