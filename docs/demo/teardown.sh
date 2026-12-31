#!/usr/bin/env bash
set -euo pipefail
ROOT=${DETFER_DEMO_ROOT:-/tmp/detfer-demo}
if [[ -x "$ROOT/teardown.sh" ]]; then
  "$ROOT/teardown.sh"
fi
