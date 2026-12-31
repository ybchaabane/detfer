#!/usr/bin/env bash
# Rebuild the isolated alpha/gamma demo, record the TUI with VHS, then tear down.
set -euo pipefail

REPO=$(cd "$(dirname "$0")/../.." && pwd)
TOOLS=${DETFER_DEMO_TOOLS:-$REPO/.build/demo-tools}
mkdir -p "$TOOLS"
export PATH="${GOPATH:-$HOME/go}/bin:$TOOLS:$PATH"
# Headless Chromium in this environment needs the sandbox disabled.
export VHS_NO_SANDBOX=1

need() {
  command -v "$1" >/dev/null 2>&1
}

if ! need vhs; then
  echo "vhs is required: go install github.com/charmbracelet/vhs@latest" >&2
  exit 1
fi
if ! need ffmpeg; then
  echo "ffmpeg is required to render the demo GIF" >&2
  exit 1
fi
if ! need ttyd; then
  if [[ ! -x "$TOOLS/ttyd" ]]; then
    arch=$(uname -m)
    case "$arch" in
      x86_64) ttyd_asset=ttyd.x86_64 ;;
      aarch64|arm64) ttyd_asset=ttyd.aarch64 ;;
      *) echo "unsupported architecture for ttyd: $arch" >&2; exit 1 ;;
    esac
    curl -fsSL -o "$TOOLS/ttyd" "https://github.com/tsl0922/ttyd/releases/download/1.7.7/$ttyd_asset"
    chmod +x "$TOOLS/ttyd"
  fi
  export PATH="$TOOLS:$PATH"
fi

cleanup() {
  "$REPO/docs/demo/teardown.sh" || true
}
trap cleanup EXIT

"$REPO/docs/demo/setup.sh"
cd "$REPO"
vhs docs/demo/demo.tape
ls -lh docs/demo.gif
