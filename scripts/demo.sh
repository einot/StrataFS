#!/usr/bin/env bash
# Runs strata over a local directory standing in for a bucket, and prints the
# mount command. The first run makes the filesystem. No credentials or cloud
# access required.
set -euo pipefail

root="${TMPDIR:-/tmp}/strata-demo"
bucket="$root/bucket-v3"
mountpoint="$root/mnt"
port="${STRATA_PORT:-20490}"

# This script builds a program in $root and runs it, and $root can lie in /tmp,
# where any user can create it first, as a directory or as a link. Whoever owns
# it could put another program in place of ours, so only a directory of the
# caller's own is used. find does not follow a link here.
if [[ ! -e "$root" && ! -L "$root" ]]; then
  mkdir -m 700 "$root"
fi
if [[ -z "$(find "$root" -prune -type d -user "$(id -u)")" ]]; then
  echo "demo.sh: $root is a link or belongs to another user, or is not a directory. Remove it, or set TMPDIR to a directory of your own." >&2
  exit 1
fi
chmod 700 "$root"

mkdir -p "$mountpoint"

cd "$(dirname "$0")/.."
go build -o "$root/strata" ./cmd/strata

# A mount makes no filesystem, and create refuses a bucket that has one.
if [[ ! -e "$bucket" || -z "$(ls -A "$bucket")" ]]; then
  "$root/strata" admin create --bucket "$bucket" --no-encryption
fi

# The option that keeps locking local is spelled differently on each platform.
if [[ "$(uname -s)" == "Darwin" ]]; then
  lockopts="nolocks,locallocks"
else
  lockopts="nolock"
fi

cat <<TXT
Bucket:      $bucket
Mount point: $mountpoint

Starting strata. In another terminal:

  sudo mount -t nfs -o vers=3,tcp,port=$port,mountport=$port,noresvport,nosuid,nodev,$lockopts 127.0.0.1:/ $mountpoint

and when you are done:

  sudo umount $mountpoint

TXT

exec "$root/strata" --bucket "$bucket" --listen "127.0.0.1:$port" "$@"
