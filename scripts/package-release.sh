#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 2 || ! $1 =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  printf 'usage: %s VERSION OUTPUT_DIR\n' "$0" >&2
  exit 2
fi
release_version=$1
output_dir=$2
mkdir -p -- "$output_dir"
output_dir=$(realpath -- "$output_dir")
for release_arch in amd64 arm64; do
  stage_dir=$(mktemp -d)
  CGO_ENABLED=0 GOOS=linux GOARCH=$release_arch go build -trimpath -ldflags="-s -w -X main.version=$release_version" -o "$stage_dir/route-xfer" .
  tar -C "$stage_dir" --sort=name --mtime=@0 --owner=0 --group=0 --numeric-owner -cf - route-xfer | gzip -n > "$output_dir/route-xfer-v${release_version}-linux-${release_arch}.tar.gz"
  rm -rf -- "$stage_dir"
done
(
  cd "$output_dir"
  sha256sum route-xfer-v"$release_version"-linux-*.tar.gz > SHA256SUMS
)
