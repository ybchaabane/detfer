# detfer v0.3.0

This release finishes the rename from route-xfer to detfer and adds the
commands, checks, and transfer hardening that landed after v0.2.1. Executors
still run the copy. A cross-node transfer remains a direct pull.

Since v0.2.1, this release changes configuration, setup, and transfers:

- Config, job state, the remote runtime, managed SSH files, and environment
  variables now use detfer names. Move `~/.config/route-xfer` to
  `~/.config/detfer`, or set `DETFER_CONFIG` instead of `ROUTE_XFER_CONFIG`.
  Jobs stored under the old route-xfer state directory are not reused.
- A missing config file is fatal. `config init` writes a starter file, and
  `config check` validates it. The loader accepts the documented TOML subset
  and rejects unused `locations.remote` keys.
- Controller SSH, rsync, scp, and source-resolution SSH use BatchMode.
  Cross-node sources expand and confine on the source host. The worker
  repeats that check immediately before rsync starts.
- A cross-node submit keeps the forwarded agent until second-hop SSH has
  authenticated. The job stays `AUTHENTICATING` until then.
- `doctor` checks transfer tools and location roots. `setup --local-only` and
  `doctor --local-only` do not require a local SSH agent.
- `jobs` shows paths, progress, time, and errors. `wait` and `follow` accept
  `--timeout`, leave the job running on expiry, and `follow` streams both log
  streams by default.
- `cp` accepts `--exclude`, `--bwlimit`, `--compress`, and `--checksum`.
  Dry-run reports source size and destination free space when those values
  can be measured.
- The TUI tails live logs, can set the same rsync flags, completes location
  names, and reuses one SSH master per executor while it is open.
- Release archives include macOS amd64 and arm64 controller binaries.
  Executors remain Linux.

Run `setup` again on each executor after upgrading. Download a static Linux
or macOS archive and verify it against `SHA256SUMS`. See the
[README](https://github.com/ybchaabane/detfer#quickstart) for setup and the
[upgrade guide](https://github.com/ybchaabane/detfer/blob/main/docs/release.md)
if you already run an older version.
