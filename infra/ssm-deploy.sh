# shellcheck shell=sh
# The body of the Systems Manager document "seatkz-deploy", run as root on the
# server. Terraform puts two lines above it: version='<commit>' and
# image='ghcr.io/<owner>/seatkz-server'.
: "${version:?}" "${image:?}"
set -eu
home=${SEATKZ_HOME:-/opt/seatkz}

# A first deployment may arrive while the new server is still installing Docker.
if command -v cloud-init >/dev/null; then cloud-init status --wait >/dev/null || true; fi

# The version's compose file and scripts come out of its own image.
release=$home/releases/$version
if [ ! -f "$release/deploy.sh" ]; then
  docker pull --quiet "$image:$version"
  rm -rf "$release" "$release.new"
  mkdir -p "$home/releases"
  container=$(docker create "$image:$version")
  docker cp "$container:/usr/local/share/seatkz/deploy" "$release.new"
  docker rm "$container" >/dev/null
  mv "$release.new" "$release"
fi

# One stream, because Systems Manager keeps little of the error stream.
exec bash "$release/deploy.sh" "$version" 2>&1
