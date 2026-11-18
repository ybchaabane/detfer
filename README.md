# route-xfer

`route-xfer` starts rsync transfers between configured remote filesystem locations.
The destination node runs the worker. It pulls from a different source node over
SSH or copies locally when both locations are on the same node. Bulk data does
not pass through the controller. Arbitrary multi-hop routes are not supported.

## Get started

Requires Go 1.26, OpenSSH and rsync on the remote nodes, `flock` on the executor,
and a local SSH agent loaded with the identities needed for both hops. Define
nodes and filesystem locations in `~/.config/route-xfer/config.toml` using
[the configuration guide](docs/configuration.md). A cross-node executor needs
`forward_agent = true`. Mark nodes for the combined jobs view with
`executor = true`. `ROUTE_XFER_CONFIG` can point to another config file.

Build a static binary so the remote install does not depend on the controller's
glibc version:

```bash
build_dir=$(mktemp -d)
CGO_ENABLED=0 go build -o "$build_dir/route-xfer" .
```

The source and destination SSH aliases must already work from the controller,
and their host keys must be in the controller's `~/.ssh/known_hosts`. Setup
installs the runtime and a tool-owned SSH configuration on the executor. It
copies public key selectors and known host records; it never uploads private
keys. Replace the example node names with those in your config:

```bash
"$build_dir/route-xfer" setup DEST_NODE --targets DEST_NODE,SOURCE_NODE --binary "$build_dir/route-xfer"
"$build_dir/route-xfer" doctor DEST_NODE --targets DEST_NODE,SOURCE_NODE
```

For copies between two locations on one node, use `setup NODE --local-only`
and `doctor NODE --local-only`; no second-hop SSH target is needed.

Preview a copy, then submit it. A normal `cp` returns a job ID after startup;
`--foreground` waits for a terminal state.
Use `--verify` to compare SHA-256 hashes after the copy; this reads every
copied regular file again on both remotes.

```bash
"$build_dir/route-xfer" plan SOURCE_LOCATION:path DEST_LOCATION:unique-destination
"$build_dir/route-xfer" cp --dry-run SOURCE_LOCATION:path DEST_LOCATION:unique-destination
"$build_dir/route-xfer" cp SOURCE_LOCATION:path DEST_LOCATION:unique-destination
"$build_dir/route-xfer" cp --verify SOURCE_LOCATION:path DEST_LOCATION:another-unique-destination
"$build_dir/route-xfer" jobs --executor DEST_NODE
"$build_dir/route-xfer" status JOB_ID
"$build_dir/route-xfer" logs JOB_ID --stream stderr
"$build_dir/route-xfer" gc DEST_NODE --dry-run
"$build_dir/route-xfer" prune DEST_NODE
```

Check the copy at the destination before removing any temporary test data.
`COMPLETED` means rsync exited successfully. With `--verify`, it also means
the source and destination manifests matched. See
[transfer semantics](docs/transfers.md) for `--contents`,
`--overwrite`, retry, and progress behavior.

Remote jobs are stored under `~/.local/state/route-xfer/jobs` on the executor.

## Current validation

On 2026-11-11, `setup` and `doctor` passed for two executor/source pairs.
The first pair passed detached file, directory, and `--contents` copies with
SHA-256 verification. The second pair passed a copy into a project filesystem.
A disposable 256 MiB job was cancelled after about 45 MB reached the destination,
then retried to `COMPLETED`. A second 256 MiB job survived a deliberately killed
worker and completed on retry after retaining a partial destination. Independent
source and destination hashes matched, the job process groups exited, and all
disposable files were removed. See the
project roadmap for remaining limits.

Developers can use the [manual remote test guide](docs/manual-testing.md) with
their own aliases and disposable destinations. `go test ./...` also runs a
synthetic detached transfer without SSH hosts.
