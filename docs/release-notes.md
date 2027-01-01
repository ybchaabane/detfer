# detfer v0.4.0

This release adds source-side push when only the source is an executor,
destination pulls through a configured `proxy_jump` node, and built-in
`detfer completion` scripts for Bash, Zsh, and Fish.

The worker now rechecks a confined push destination immediately before rsync,
requires location-root metadata on preview and submit, and pins
`managed_config` to the tool-owned SSH file. A fast rsync exit is classified
from its status instead of failing identity recording. Verification waits
longer for a slow second-hop SSH master.

Download a static Linux or macOS archive and verify it against `SHA256SUMS`.
See the [README](https://github.com/ybchaabane/detfer#quickstart) for setup
and the [upgrade guide](https://github.com/ybchaabane/detfer/blob/main/docs/release.md)
if you already run an older version. Run `setup` again on each executor after
upgrading.
