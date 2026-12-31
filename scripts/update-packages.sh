#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 1 || ! $1 =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  printf 'usage: %s VERSION\n' "$0" >&2
  exit 2
fi

version=$1
root=$(cd "$(dirname "$0")/.." && pwd)
tmpdir=$(mktemp -d)
trap 'rm -rf -- "$tmpdir"' EXIT

download() {
  local name=$1
  curl -fsSL -o "$tmpdir/$name" "https://github.com/ybchaabane/detfer/releases/download/v${version}/$name"
  sha256sum "$tmpdir/$name" | awk '{print $1}'
}

darwin_arm=$(download "detfer-v${version}-darwin-arm64.tar.gz")
darwin_amd=$(download "detfer-v${version}-darwin-amd64.tar.gz")
linux_arm=$(download "detfer-v${version}-linux-arm64.tar.gz")
linux_amd=$(download "detfer-v${version}-linux-amd64.tar.gz")

python3 - "$root" "$version" "$darwin_arm" "$darwin_amd" "$linux_arm" "$linux_amd" <<'PY'
import pathlib, re, sys
root, version, darwin_arm, darwin_amd, linux_arm, linux_amd = sys.argv[1:]

formula = pathlib.Path(root) / "packaging/homebrew/detfer.rb"
text = formula.read_text()
text = re.sub(r'version "[0-9]+\.[0-9]+\.[0-9]+"', f'version "{version}"', text, count=1)
text = re.sub(r'detfer-v[0-9]+\.[0-9]+\.[0-9]+', f'detfer-v{version}', text)
text = re.sub(r'/v[0-9]+\.[0-9]+\.[0-9]+/', f'/v{version}/', text)
for arch, digest in {
    "darwin-arm64": darwin_arm,
    "darwin-amd64": darwin_amd,
    "linux-arm64": linux_arm,
    "linux-amd64": linux_amd,
}.items():
    text = re.sub(
        rf'(detfer-v{re.escape(version)}-{arch}\.tar\.gz"\n\s+sha256 ")[0-9a-f]+(")',
        rf'\g<1>{digest}\2',
        text,
    )
formula.write_text(text)

pkgbuild = pathlib.Path(root) / "packaging/aur/detfer-bin/PKGBUILD"
pkg = pkgbuild.read_text()
pkg = re.sub(r'^pkgver=.*$', f'pkgver={version}', pkg, flags=re.M)
pkg = re.sub(r"^sha256sums_x86_64=\('.*'\)$", f"sha256sums_x86_64=('{linux_amd}')", pkg, flags=re.M)
pkg = re.sub(r"^sha256sums_aarch64=\('.*'\)$", f"sha256sums_aarch64=('{linux_arm}')", pkg, flags=re.M)
pkgbuild.write_text(pkg)

srcinfo = pathlib.Path(root) / "packaging/aur/detfer-bin/.SRCINFO"
info = srcinfo.read_text()
info = re.sub(r'pkgver = .*', f'pkgver = {version}', info)
info = re.sub(r'detfer-v[0-9]+\.[0-9]+\.[0-9]+', f'detfer-v{version}', info)
info = re.sub(r'/v[0-9]+\.[0-9]+\.[0-9]+/', f'/v{version}/', info)
info = re.sub(r'sha256sums_x86_64 = .*', f'sha256sums_x86_64 = {linux_amd}', info)
info = re.sub(r'sha256sums_aarch64 = .*', f'sha256sums_aarch64 = {linux_arm}', info)
srcinfo.write_text(info)
PY
