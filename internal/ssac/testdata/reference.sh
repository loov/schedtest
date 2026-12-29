#!/bin/sh
# Build a benchmark fixture with the last pinned generator.
set -eu
caller=$PWD
cd "$(dirname "$0")/../../.."
ref=6e6945b575d4fa67fa7b8cb73eba8eca0bf1b98c
tmp=$(mktemp -d)
tmp=$(cd "$tmp" && pwd)
trap 'rm -rf "$tmp"' EXIT
git archive --format=tar --output="$tmp/source.tar" "$ref"
mkdir "$tmp/source"
tar -xf "$tmp/source.tar" -C "$tmp/source"
cd "$tmp/source"
export GOWORK=off GOFLAGS=-buildvcs=false SCHEDTEST_SSA_CACHE="$tmp/cache"
if [ "$#" -ne 3 ] || [ "$1" != "--plan" ]; then
    echo "usage: $0 --plan fixture output" >&2
    exit 2
fi
fixture=$2
case "$fixture" in
    atomics|lanes|mutex) ;;
    *) echo "unknown plan fixture $fixture" >&2; exit 2 ;;
esac
case "$3" in
    /*) output=$3 ;;
    *) output=$caller/$3 ;;
esac
go run ./cmd/schedgen -in "internal/ssac/testdata/$fixture/plans.go" -out "$output"
