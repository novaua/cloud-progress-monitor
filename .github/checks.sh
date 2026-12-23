#!/usr/bin/env bash
# Sanity checks, on GitHub and by hand: .github/checks.sh
set -euo pipefail
cd "$(dirname "$0")/.."
fail() { echo "FAILED: $*" >&2; exit 1; }

echo "== format and vet"
bad=$(gofmt -l .)
[ -z "$bad" ] || fail "not formatted with gofmt: $bad"
go vet ./...

echo "== standard library only"
[ "$(go list -m all | wc -l)" = 1 ] || fail "go.mod has a dependency"
go mod tidy -diff

echo "== no account IDs or keys, in any commit"
# Names the commits, never the match: this log is public.
secret='ocid1\.[a-z0-9]+\.oc[0-9]+\.[a-z0-9-]*\.[a-z0-9.]*[a-z0-9]{20}|-----BEGIN [A-Z ]*PRIVATE KEY-----'
found=$(git log --all --format=%h -E -G "$secret")
[ -z "$found" ] || fail "an account ID or a key is in: $found"
found=$(git log --all --format=%h -E --grep="$secret")
[ -z "$found" ] || fail "an account ID or a key is in the message of: $found"
if git grep -qIE -e "$secret"; then fail "an account ID or a key is in the working tree"; fi

echo "== the program starts with the example config and asks for a login"
dir=$(mktemp -d) pid=
trap '[ -z "$pid" ] || kill "$pid" 2>/dev/null || true; rm -rf "$dir"' EXIT
port=${PORT:-18780}
go build -o "$dir/cloudmon" ./cmd/cloudmon
sed -e "s#/etc/cloudmon#$dir#; s#/var/lib/cloudmon#$dir#; s#:8780#:$port#" deploy/config.example.json > "$dir/config.json"
mkdir "$dir/oci"
openssl genrsa -out "$dir/oci/key" 2048 2>/dev/null
# A region that doesn't exist: nothing reaches Oracle.
printf '[DEFAULT]\nuser=u\ntenancy=t\nfingerprint=f\nregion=xx-test-1\nkey_file=%s\n' "$dir/oci/key" > "$dir/oci/config"
echo "only for this check" | "$dir/cloudmon" set-password -config "$dir/config.json"
"$dir/cloudmon" serve -config "$dir/config.json" 2> "$dir/log" &
pid=$!
for _ in $(seq 50); do
	grep -q 'msg=running' "$dir/log" && break
	kill -0 "$pid" 2>/dev/null || break
	sleep 0.2
done
grep -q 'msg=running' "$dir/log" || { cat "$dir/log"; fail "it doesn't start"; }
page=$(curl -sS -m 10 "http://127.0.0.1:$port/")
grep -q 'type="password"' <<< "$page" || fail "no login page"
code=$(curl -sS -m 10 -o /dev/null -w '%{http_code}' "http://127.0.0.1:$port/create")
[ "$code" = 303 ] || fail "/create without a login answers $code"
kill "$pid"
wait "$pid" || { cat "$dir/log"; fail "it doesn't stop cleanly"; }
pid=

echo "All checks passed."
