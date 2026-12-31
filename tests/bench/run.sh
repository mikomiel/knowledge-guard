#!/usr/bin/env bash
# Builds everything and measures it. README.md describes the result.
#   bash tests/bench/run.sh DIR [FLAG OF measure]...
# DIR must be new or empty, because generate refuses a directory with files.
set -euo pipefail
dir="${1:?usage: bash tests/bench/run.sh DIR [FLAG OF measure]...}"
shift
mkdir -p "$dir"
dir="$(cd "$dir" && pwd)"
cd "$(dirname "$0")/../.."
# As scripts/build_wheels.py builds a release.
export CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS="-mod=readonly -trimpath"
go build -buildvcs=true -o "$dir/knowledge-guard" ./cmd/knowledge-guard
go build -o "$dir/measure" ./tests/bench/measure
go run ./tests/bench/generate -out "$dir/corpus" >&2
exec "$dir/measure" -binary "$dir/knowledge-guard" -corpus "$dir/corpus" "$@"
