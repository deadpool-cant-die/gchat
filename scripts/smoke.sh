#!/usr/bin/env bash
set -euo pipefail
temp=$(mktemp -d)
trap 'rm -rf "$temp"' EXIT
export GOPATH="$(go env GOPATH)" GOCACHE="$(go env GOCACHE)" GOMODCACHE="$(go env GOMODCACHE)"
export HOME="$temp" GOBIN="$temp/bin"
go install -trimpath ./cmd/...
mkdir -p "$HOME/.config/gchat"
echo preserve > "$HOME/.config/gchat/.env"
run() { env -i HOME="$temp" PATH="$PATH" "$GOBIN/gchat" "$@"; }
run setup
run target add room spaces/A
run setup
test "$(cat "$HOME/.config/gchat/.env")" = preserve
test "$(run version)" = "$(awk '/^const Version = / {gsub(/"/,"",$4);print $4}' internal/app/main.go)"
id=$(run draft room --text hello --no-footer)
run show "$id" | grep -q hello
run send "$id" | grep -q dry-run
env -i HOME="$temp" PATH="$PATH" python3 scripts/client.py "$GOBIN/gchat-mcp"
