# detfer v0.4.0

This release adds source-side push when only the source is an executor,
destination pulls through a configured `proxy_jump` node, and built-in
`detfer completion` scripts for Bash, Zsh, and Fish.

Since v0.3.1, this release also changes setup, transfers, and the controller:

- The destination still pulls when it is an executor. A push is used only
  when the source is an executor and the destination is not. Two ordinary
  jobs can stage a copy through an intermediate executor.
- `proxy_jump` names a configured jump node. Setup installs that hop even
  when `--targets` omits it. The jump forwards TCP and does not store files.
- The default controller config is `~/.config/detfer/config.toml` on Linux
  and macOS. An existing macOS Application Support file is still used when
  the newer path is absent.
- The TUI colors job states, shows progress bars, and keeps the selected
  row readable. A recorded demonstration is in the README.
- Preview and submit require location-root metadata and pin
  `managed_config` to the tool-owned SSH file. The worker rechecks a
  confined push destination immediately before rsync.
- A fast rsync exit is classified from its status instead of failing
  identity recording. Verification waits longer for a slow second-hop SSH
  master.
- Tagged archives include GitHub artifact attestations. Homebrew and AUR
  recipes in this repository install those archives; they are not published
  to a tap or to the AUR yet.

Run `setup` again on each executor after upgrading. Download a static Linux
or macOS archive and verify it against `SHA256SUMS`. See the
[README](https://github.com/ybchaabane/detfer#quickstart) for setup and the
[upgrade guide](https://github.com/ybchaabane/detfer/blob/main/docs/release.md)
if you already run an older version.
