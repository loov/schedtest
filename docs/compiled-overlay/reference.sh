#!/bin/sh
# Run the last pre-audit generator and CLI tests outside the working tree.
set -eu
cd "$(dirname "$0")/../.."
ref=6e6945b575d4fa67fa7b8cb73eba8eca0bf1b98c
tmp=$(mktemp -d)
tmp=$(cd "$tmp" && pwd)
trap 'rm -rf "$tmp"' EXIT
git archive --format=tar --output="$tmp/source.tar" "$ref"
mkdir "$tmp/source"
tar -xf "$tmp/source.tar" -C "$tmp/source"
cd "$tmp/source"
export GOWORK=off GOFLAGS=-buildvcs=false SCHEDTEST_SSA_CACHE="$tmp/cache"
go test -count=1 -timeout 30m ./cmd/schedgen ./internal/compiler ./cmd/schedtest
go test -count=1 -run '^FuzzRunnerAgreement$' ./internal/modeltest
