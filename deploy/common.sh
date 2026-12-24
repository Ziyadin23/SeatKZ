# shellcheck shell=bash
# Shared by the scripts that run on the server. Sourced, not run.

home=${SEATKZ_HOME:-/opt/seatkz} # releases/, the settings file, the lock
env_file=$home/env

# The AWS CLI is a snap, which not every way of starting a script puts in PATH.
PATH=$PATH:/snap/bin

# AWS_REGION, written once when the server was made.
if [[ -r /etc/seatkz/host.env ]]; then
  set -a
  # shellcheck source=/dev/null
  . /etc/seatkz/host.env
  set +a
fi

die() {
  echo "error: $*" >&2
  exit 1
}

# compose_for VERSION ARGS...: docker compose with that version's file and images.
compose_for() {
  local version=$1
  shift
  IMAGE_TAG=$version docker compose --env-file "$env_file" -f "$home/releases/$version/compose.yml" "$@"
}

# The version that last started successfully, or nothing.
current_version() {
  local target
  target=$(readlink "$home/current" 2>/dev/null) || return 0
  basename "$target"
}
