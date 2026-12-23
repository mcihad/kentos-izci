#!/bin/sh
# Checks out the KentOS component kit the web UI is built with, at the commit
# named in web/kentos-components.ref, for CI and other clean machines.
#
#   scripts/fetch-kit.sh [directory]     default: ../kentos-components
#
# The lockfile of the web UI contains the kit's dependencies, so the newest
# commit of the kit does not always install. TOKEN gives read access when the
# repository of the kit is private; KIT_REPOSITORY names another one.
set -eu

root=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
dir=${1:-$root/../kentos-components}
ref=$(tr -d '[:space:]' < "$root/web/kentos-components.ref")
repository=${KIT_REPOSITORY:-github.com/mcihad/kentos-components}

if [ -e "$dir" ]; then
	echo "$dir exists; check out $ref there yourself" >&2
	exit 1
fi
auth=
if [ -n "${TOKEN:-}" ]; then auth="x-access-token:$TOKEN@"; fi

git init --quiet "$dir"
# The address is not stored, so the token does not stay on the disk.
git -C "$dir" fetch --quiet --depth 1 "https://$auth$repository.git" "$ref"
git -C "$dir" checkout --quiet --detach FETCH_HEAD
echo "kentos-components at $ref"
