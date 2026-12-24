#!/usr/bin/env bash
# Runs all tests, and fails when they cover less than 90% of the statements:
#   .github/coverage.sh [flags for go test]
# The simulated account (ocitest) is test code and doesn't count.
set -euo pipefail
cd "$(dirname "$0")/.."
least=90
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
go test -covermode=atomic -coverpkg=./cmd/...,./internal/... -coverprofile="$dir/all" "$@" ./...
grep -v '/internal/oci/ocitest/' "$dir/all" > "$dir/ours"
go tool cover -func="$dir/ours" > "$dir/report"
total=$(awk '$1 == "total:" { sub("%", "", $NF); print $NF }' "$dir/report")
[[ $total =~ ^[0-9]+(\.[0-9]+)?$ ]] || { echo "FAILED: the coverage can't be read" >&2; exit 1; }
echo "Functions covered least:"
grep -v '^total:' "$dir/report" | awk '{ p = $NF; sub("%", "", p); print p "%", $1, $2 }' | sort -n | awk 'NR <= 10'
echo "Coverage: $total% (at least $least%)"
[ -z "${GITHUB_STEP_SUMMARY:-}" ] || echo "Test coverage: **$total%** (at least $least%)" >> "$GITHUB_STEP_SUMMARY"
awk -v t="$total" -v l="$least" 'BEGIN { exit !(t >= l) }' || { echo "FAILED: the coverage is under $least%" >&2; exit 1; }
