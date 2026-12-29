#!/bin/sh
# Run frozen generator, CLI and interpreter checks outside the working tree.
set -eu
caller=$PWD
cd "$(dirname "$0")/../.."
ref=6e6945b575d4fa67fa7b8cb73eba8eca0bf1b98c
case "${1-}:$#" in
    --interpreter:1) ref=b884ccc180e2ab88e51ef487de11647e9b0cd7c8 ;;
esac
tmp=$(mktemp -d)
tmp=$(cd "$tmp" && pwd)
trap 'rm -rf "$tmp"' EXIT
git archive --format=tar --output="$tmp/source.tar" "$ref"
mkdir "$tmp/source"
tar -xf "$tmp/source.tar" -C "$tmp/source"
cd "$tmp/source"
export GOWORK=off GOFLAGS=-buildvcs=false SCHEDTEST_SSA_CACHE="$tmp/cache"
if [ "$#" -ne 0 ]; then
    case "$1:$#" in
        --interpreter:1)
            go test -count=1 -timeout 30m -run '^Test(StudyGeneral|StudyCounters|StudyDynamic|StudyBinding|GenerateBlocksIgnoresRegistered|NarrowRegion|ArrayRegion|CompiledPanicCount)$' .
            exit
            ;;
        --plan:3) fixture=$2 ;;
        *) echo "usage: $0 [--interpreter | --plan fixture output]" >&2; exit 2 ;;
    esac
    case "$fixture" in
        atomics|lanes|mutex) ;;
        *) echo "unknown plan fixture $fixture" >&2; exit 2 ;;
    esac
    case "$3" in
        /*) output=$3 ;;
        *) output=$caller/$3 ;;
    esac
    go run ./cmd/schedgen -in "internal/ssac/testdata/$fixture/plans.go" -out "$output"
    exit
fi
go test -count=1 -timeout 30m ./cmd/schedgen ./internal/compiler ./cmd/schedtest
go test -count=1 -run '^FuzzRunnerAgreement$' ./internal/modeltest
go test -count=1 -run '^TestFixed(Atomic|Lane|Mutex)PlanSSA$' .
