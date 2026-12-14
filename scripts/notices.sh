#!/usr/bin/env bash
# Resolve module versions from the executable, including platform-specific dependencies.
set -euo pipefail
dest=$1
shift
mkdir -p "$dest"
root=$(go env GOROOT)
if [[ ! -f "$root/LICENSE" ]]; then root=$(dirname "$root"); fi
cp "$root/LICENSE" "$dest/Go-LICENSE"
for license in "$(go env GOROOT)"/src/vendor/golang.org/x/*/LICENSE; do
  if [[ -f "$license" ]]; then cp "$license" "$dest/Go-$(basename "$(dirname "$license")")-LICENSE"; fi
done
for file in "$@"; do
  go version -m "$file" | awk '$1 == "dep" { print $2 "@" $3 }'
done | sort -u | while read -r module; do
  dir=$(go list -m -f '{{.Dir}}' "${module%@*}")
  [[ "$(go list -m -f '{{.Version}}' "${module%@*}")" == "${module#*@}" ]]
  [[ -f "$dir/LICENSE" ]]
  target="$dest/$module"
  mkdir -p "$target"
  for name in "LICENSE*" "NOTICE*" "COPYING*"; do
    for f in "$dir"/$name; do
      if [[ -f "$f" ]]; then cp "$f" "$target/"; fi
    done
  done
done
test -f "$dest"/github.com/modelcontextprotocol/go-sdk@*/LICENSE
