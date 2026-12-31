# detfer

![detfer TUI demonstration](docs/demo.gif)

The recording uses a local `alpha` and `gamma` environment. Recreate it with
[`docs/demo/record.sh`](docs/demo/record.sh).

Run rsync transfers between machines you reach over SSH. The destination runs
the copy, so you can close your terminal and check the job later. For a transfer
between two machines, the destination pulls directly from the source. When both
paths are on the same machine, it runs a local copy there.

I started this tool a few months ago because I wanted to move files between
machines without sending the data through my laptop or keeping a terminal open.
I came back to it with a coding agent to polish the setup and terminal UI. If
you do this kind of transfer often, you might find it useful too.

## Quickstart

1. Download the Linux or macOS amd64 or arm64 controller binary from
   [GitHub Releases](https://github.com/ybchaabane/detfer/releases) and
   [check the archive checksum](docs/release.md#install). Executors still need
   a Linux runtime; `setup --binary` must point at a Linux build. To build from
   source with Go 1.26 or newer, run
   `CGO_ENABLED=0 go install github.com/ybchaabane/detfer@latest`, or
   `CGO_ENABLED=0 go build -o detfer .` in a checkout.
2. Run `./detfer config init` and edit `~/.config/detfer/config.toml`, replacing
   the SSH aliases and filesystem roots with your own. The commands below use
   the example's node and location names. See the
   [configuration guide](docs/configuration.md) for all options. Then run
   `./detfer config check`.
3. Check that the SSH aliases work from your controller and that their verified
   host keys are in `~/.ssh/known_hosts`. The destination needs Linux, rsync,
   and `flock`. A cross-node copy also needs OpenSSH, rsync, GNU `find`,
   `sha256sum`, and `readlink` on the source, and an SSH agent with the
   required identities. Enable `forward_agent` only on a destination you trust
   with access to that agent.

From the directory containing the extracted or built binary, install the
runtime on the destination and check the route:

```bash
./detfer setup gamma --targets gamma,alpha --binary ./detfer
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

For two locations on the same node, run `setup NODE --local-only --binary
./detfer` and `doctor NODE --local-only`. That route needs only the
controller-to-executor SSH connection.

## Documentation

- [Configuration and SSH setup](docs/configuration.md)
- [Transfer previews, overwrite rules, and recovery](docs/transfers.md)
- [Install, upgrade, and rollback](docs/release.md)
- [Manual SSH smoke tests](docs/manual-testing.md)
- [Project roadmap](https://github.com/ybchaabane/detfer/issues)

The supported routes are same-node copies and direct pulls. The destination
must be able to reach the source over SSH for a direct pull. Go tests include
a synthetic detached transfer that runs without SSH hosts.

## License

[MIT](LICENSE)
