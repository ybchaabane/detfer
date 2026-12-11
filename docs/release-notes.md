# detfer v0.2.1

The first public release of detfer, a small tool for running detached rsync
transfers over SSH. It handles direct pulls between two machines and copies
between two locations on the same machine.

Since v0.2.0, this release hardens how detfer uses SSH and remote files:

- The SSH agent is forwarded only for previews, submissions, and retries, not
  while `status`, `logs`, `jobs`, or the TUI poll a job.
- `setup` creates its remote directories as owner-only and refuses parent
  directories that another user owns or can write to.
- Node names, location names, and SSH aliases are checked so they cannot be read
  as ssh options or shell syntax.
- Symlinks under a location root can no longer redirect a copy outside it.
- Remote logs and errors are escaped before they are printed to a terminal.
- `detfer --help` describes each command, and
  `go install github.com/ybchaabane/detfer@latest` works.

Run `setup` again on each executor after upgrading. Download a static Linux
amd64 or arm64 archive and verify it against `SHA256SUMS`. See the
[README](https://github.com/ybchaabane/detfer#quickstart) for setup and the
[upgrade guide](https://github.com/ybchaabane/detfer/blob/main/docs/release.md)
if you already run an older version.
