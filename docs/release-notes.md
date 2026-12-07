# route-xfer v0.2.0

The first public release of route-xfer, a small tool for running detached rsync
transfers over SSH. It handles direct pulls between two machines and copies
between two locations on the same machine.

Since v0.1.0:

- The terminal UI previews transfers before submission and selects the new job
  so you can follow its status.
- The jobs and details panes are easier to navigate while transfers run.
- Recovery tests cover an unavailable executor and retry after reconnection.
- The README now walks through installing the binary and running a verified copy.

Download a static Linux amd64 or arm64 archive and verify it against
`SHA256SUMS`. See the [README](https://github.com/ybchaabane/route-xfer#quickstart)
for setup and the [upgrade guide](https://github.com/ybchaabane/route-xfer/blob/main/docs/release.md)
if you already run an older version.
