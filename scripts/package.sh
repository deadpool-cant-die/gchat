#!/usr/bin/env bash
set -euo pipefail
version=v$(awk '/^const Version = / {gsub(/"/,"",$4);print $4}' internal/app/main.go)
[[ "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]
[[ "${RELEASE_TAG:-$version}" == "$version" ]]
mkdir -p dist
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
for os in darwin linux; do
  for arch in amd64 arm64; do
    name=gchat_${version}_${os}_${arch}
    dir="$stage/$name"
    mkdir "$dir"
    CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -mod=readonly -trimpath -buildvcs=false -o "$dir/" ./cmd/...
    cp LICENSE README.md README.ko.md "$dir/"
    bash scripts/notices.sh "$dir/licenses" "$dir/gchat" "$dir/gchat-mcp"
    python3 scripts/archive.py "$dir" "dist/$name.tar.gz"
  done
done
python3 scripts/formula.py "$version" > dist/gchat.rb
cd dist
shasum -a 256 gchat_${version}_{darwin,linux}_{amd64,arm64}.tar.gz gchat.rb > checksums.txt
shasum -a 256 -c checksums.txt
cd ..
python3 scripts/verify.py
