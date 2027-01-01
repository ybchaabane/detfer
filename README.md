# detfer

[![CI](https://github.com/ybchaabane/detfer/actions/workflows/ci.yml/badge.svg)](https://github.com/ybchaabane/detfer/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/ybchaabane/detfer)](https://github.com/ybchaabane/detfer/releases)
[![License](https://img.shields.io/github/license/ybchaabane/detfer)](LICENSE)
[![Go](https://img.shields.io/github/go-mod/go-version/ybchaabane/detfer)](go.mod)

Detached rsync transfers over SSH. A Linux executor runs the copy, so the
controller can disconnect and check the job later. Cross-node data moves
directly from the source to the destination. Same-node copies stay on that
machine. The destination pulls when it is an executor; otherwise the source
can push if it is an executor.

![detfer TUI demonstration](docs/demo.gif)

The recording uses a local `alpha` and `gamma` environment. Recreate it with
[`docs/demo/record.sh`](docs/demo/record.sh).

The controller may be Linux or macOS. Executors must be Linux. See
[transfer architecture](docs/transfers.md#architecture) for the control and
data paths, and [alternatives](docs/alternatives.md) for how this differs
from rsync, scp, rclone, and Globus.

I started this tool a few months ago because I wanted to move files between
machines without sending the data through my laptop or keeping a terminal open.
I came back to it with a coding agent to polish the setup and terminal UI. If
you do this kind of transfer often, you might find it useful too.

## Quickstart

1. Download the controller archive for your operating system and architecture
   from [GitHub Releases](https://github.com/ybchaabane/detfer/releases) and
   [check the archive checksum](docs/release.md#install). The current release
   is `v0.3.1`. Features documented on this branch after that tag, including
   `proxy_jump`, source-side push, and `detfer completion`, need a checkout
   build until the next release. If the controller is macOS, also download
   the Linux archive that matches the executor. To build from source with Go
   1.26 or newer, run `CGO_ENABLED=0 go build -o detfer .` in a checkout.
   `go install github.com/ybchaabane/detfer@latest` installs the latest
   release tag. A source build on macOS is a controller binary; build or
   download a Linux binary for `setup --binary`.
2. Run `./detfer config init`. Edit the path printed by that command,
   replacing the SSH aliases and filesystem roots with your own. The default
   is `~/.config/detfer/config.toml`, or `$XDG_CONFIG_HOME/detfer/config.toml`
   when that variable is set. `$DETFER_CONFIG` overrides the default. The
   commands below use the example's node and location names. See the
   [configuration guide](docs/configuration.md) for options and examples.
   Then run `./detfer config check`.
3. Check that the SSH aliases work from your controller and that their verified
   host keys are in `~/.ssh/known_hosts`. The executor needs Linux, rsync, and
   `flock`. A pull uses the destination as the executor. A push uses the
   source when only that node is an executor. A cross-node copy also needs
   OpenSSH, rsync, GNU `find`, `sha256sum`, and `readlink` on the other host,
   and an SSH agent with the required identities. Enable `forward_agent` only
   on an executor you trust with access to that agent.

From the directory containing the controller binary, install a Linux runtime
on the executor and check the route. On a Linux controller whose
architecture matches the executor, `--binary ./detfer` is enough. Otherwise
point `--binary` at the Linux build. The example below pulls onto `gamma`:

```bash
./detfer setup gamma --targets gamma,alpha --binary ./detfer-linux
./detfer doctor gamma --targets gamma,alpha
```

Replace `report.tar` with a file in the source location. Preview the transfer,
then submit it to a new destination and check the job:

```bash
./detfer cp --dry-run alpha-work:report.tar gamma-project:report.tar
./detfer cp --verify alpha-work:report.tar gamma-project:report.tar
./detfer jobs --executor gamma
```

Use `./detfer tui --executor gamma` to browse jobs from the terminal.
The copy command returns a job ID that you can pass to `status`, `logs`,
`cancel`, or `retry`. With `--verify`, the worker reads the copied files again
to compare SHA-256 hashes. Add `--foreground` to wait for the outcome.
Shell completions are described in the [release guide](docs/release.md#completions).

For two locations on the same Linux node, run `setup NODE --local-only --binary
./detfer-linux` and `doctor NODE --local-only`. That route needs only the
controller-to-executor SSH connection.

## Documentation

- [Configuration, SSH setup, and examples](docs/configuration.md)
- [Transfer architecture, previews, overwrite rules, and recovery](docs/transfers.md)
- [Alternatives](docs/alternatives.md)
- [Install, upgrade, rollback, packages, and verification](docs/release.md)
- [Manual SSH smoke tests](docs/manual-testing.md)
- [Project roadmap](https://github.com/ybchaabane/detfer/issues)

The supported routes are same-node copies, direct pulls, pulls through a
configured jump node, and source-side pushes. A pull needs the destination
to reach the source over SSH, either directly or through `proxy_jump`. A
push is used when only the source is an executor and it can reach the
destination. If an intermediate executor can reach both sides, two ordinary
jobs can stage the copy; see
[routes and reachability](docs/transfers.md#routes-and-reachability).
Go tests include a synthetic detached transfer that runs without SSH hosts.
Disposable SSH integration tests run with `go test -tags=integration`.

## License

[MIT](LICENSE)
