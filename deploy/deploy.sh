#!/bin/bash
# Builds the committed code locally and deploys it over SSH.
#
#   deploy/deploy.sh root@<droplet> [ssh options...]
#   deploy/deploy.sh root@<droplet> -i ~/.ssh/some_key
#
# Each deploy gets its own directory in /opt/requestcatcher/releases. If the new
# release isn't healthy after restarting, the previous one is restored.
set -euo pipefail

if [ $# -lt 1 ]; then
  echo "usage: $0 user@host [ssh options...]" >&2
  exit 2
fi
target=$1
shift
remote() { ssh "${ssh_opts[@]}" "$target" "$@"; }
ssh_opts=(-o ConnectTimeout=10 "$@")

cd "$(dirname "$0")/.."

if ! git diff --quiet HEAD --; then
  echo "error: commit or stash your changes first" >&2
  exit 1
fi
release=$(date -u +%Y%m%dT%H%M%SZ)-$(git rev-parse --short HEAD)

echo "==> Checking $target"
remote 'bash -s' <<'REMOTE'
set -eu
fail() { echo "error: $1" >&2; exit 1; }
[ "$(id -u)" = 0 ] || fail "must connect as root"
[ "$(uname -m)" = x86_64 ] || fail "expected an x86_64 server"
[ -s /etc/requestcatcher/env ] || fail "/etc/requestcatcher/env is missing (it must set PPROFPW)"
[ -s /etc/letsencrypt/live/requestcatcher.com/fullchain.pem ] || fail "the RSA TLS certificate is missing"
[ -s /etc/letsencrypt/live/requestcatcher.com-ecdsa/fullchain.pem ] || fail "the ECDSA TLS certificate is missing"
REMOTE

echo "==> Testing and building $release"
go test ./...
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
chmod 755 "$stage"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o "$stage/request-catcher" .
(cd frontend && rm -rf dist && npm ci && npm run build)
mkdir -p "$stage/frontend" "$stage/config" "$stage/deploy"
# Keep timestamps: the server ignores .gz files older than their originals.
cp -pR frontend/dist frontend/favicon.ico "$stage/frontend/"
cp -p config/production.json "$stage/config/"
cp -p deploy/requestcatcher.service "$stage/deploy/"

echo "==> Uploading"
# COPYFILE_DISABLE stops macOS tar from adding ._* files.
COPYFILE_DISABLE=1 tar -C "$stage" -czf - . | remote "set -e
  mkdir -p /opt/requestcatcher/releases/$release
  tar -C /opt/requestcatcher/releases/$release --no-same-owner -xzf -"

echo "==> Activating"
remote "bash -s -- $release" <<'REMOTE'
set -euo pipefail
base=/opt/requestcatcher
new=$base/releases/$1
previous=$(readlink "$base/current" || true)

activate() {
  install -m 644 "$1/deploy/requestcatcher.service" /etc/systemd/system/requestcatcher.service &&
    ln -sfn "$1" "$base/current.tmp" &&
    mv -T "$base/current.tmp" "$base/current" &&
    systemctl daemon-reload &&
    systemctl enable --quiet requestcatcher &&
    systemctl restart requestcatcher
}

# Checks HTTPS, including that the certificate is valid.
healthy() {
  for _ in 1 2 3 4 5 6 7 8 9 10; do
    sleep 1
    if curl -fs -m 3 -o /dev/null --resolve requestcatcher.com:443:127.0.0.1 \
      https://requestcatcher.com/statusz; then
      return 0
    fi
  done
  return 1
}

if activate "$new" && healthy; then
  echo "deployed $1"
  # Keep the five newest releases.
  ls -1d "$base"/releases/* | sort -r | tail -n +6 | xargs -r rm -rf --
  exit 0
fi

echo "error: $1 isn't healthy; recent logs:" >&2
journalctl -u requestcatcher -n 20 --no-pager >&2 || true
if [ -n "$previous" ]; then
  echo "restoring $(basename "$previous")" >&2
  if activate "$previous" && healthy; then
    echo "restored" >&2
  else
    echo "error: the previous release isn't healthy either" >&2
  fi
fi
exit 1
REMOTE
