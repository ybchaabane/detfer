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
go_root=$(go env GOROOT)
go_license="$go_root/LICENSE"
if [[ ! -f $go_license ]]; then
  # Homebrew puts LICENSE beside libexec, which is its GOROOT.
  go_license="$go_root/../LICENSE"
fi

shopt -s nullglob
for release_os in linux darwin; do
  for release_arch in amd64 arm64; do
    stage_dir=$(mktemp -d)
    trap 'rm -rf -- "$stage_dir"' EXIT
    CGO_ENABLED=0 GOOS=$release_os GOARCH=$release_arch go build -trimpath -ldflags="-s -w -X main.version=$release_version" -o "$stage_dir/detfer" .
    install -m 644 LICENSE "$stage_dir/LICENSE"
    install -Dm 644 "$go_license" "$stage_dir/licenses/Go/LICENSE"
    install -Dm 644 "$go_root/PATENTS" "$stage_dir/licenses/Go/PATENTS"
    CGO_ENABLED=0 GOOS=$release_os GOARCH=$release_arch go list -deps \
      -f '{{with .Module}}{{if not .Main}}{{.Path}}{{"\t"}}{{.Dir}}{{end}}{{end}}' . |
      sort -u | while IFS=$'\t' read -r module directory; do
        [[ -n $module ]] || continue
        notices=("$directory"/{LICENSE,LICENCE,COPYING,NOTICE,PATENTS}*)
        if (( ${#notices[@]} == 0 )); then
          printf 'missing license notice for %s\n' "$module" >&2
          exit 1
        fi
        for notice in "${notices[@]}"; do
          install -Dm 644 "$notice" "$stage_dir/licenses/$module/${notice##*/}"
        done
      done
    tar -C "$stage_dir" --sort=name --mtime=@0 --owner=0 --group=0 --numeric-owner -cf - detfer LICENSE licenses | gzip -n > "$output_dir/detfer-v${release_version}-${release_os}-${release_arch}.tar.gz"
    rm -rf -- "$stage_dir"
    trap - EXIT
  done
done
(
  cd "$output_dir"
  sha256sum detfer-v"$release_version"-*.tar.gz > SHA256SUMS
)
