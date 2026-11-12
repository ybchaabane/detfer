# remote-xfer

`remote-xfer` starts rsync transfers between configured remote filesystem locations.
The destination node runs the worker and pulls from the source over SSH; bulk
data does not pass through the controller. The current transfer implementation
supports a remote source and a different executor destination. It does not yet
support same-node copies or arbitrary multi-hop routes.

## Get started

Requires Go 1.26, OpenSSH, rsync on the remote nodes, and a local SSH agent
loaded with the identities needed for both hops. Define nodes and filesystem
locations in `~/.config/remote-xfer/config.toml` using
[the configuration guide](docs/configuration.md). The destination node must
have `forward_agent = true`. `REMOTE_XFER_CONFIG` can point to another config file.

Build a static binary so the remote install does not depend on the controller's
glibc version:

```bash
build_dir=$(mktemp -d)
CGO_ENABLED=0 go build -o "$build_dir/remote-xfer" .
```

The source and destination SSH aliases must already work from the controller,
and their host keys must be in the controller's `~/.ssh/known_hosts`. Setup
installs the runtime and a tool-owned SSH configuration on the executor. It
copies public key selectors and known host records; it never uploads private
keys. Replace the example node names with those in your config:

```bash
"$build_dir/remote-xfer" setup DEST_NODE --targets DEST_NODE,SOURCE_NODE --binary "$build_dir/remote-xfer"
"$build_dir/remote-xfer" doctor DEST_NODE --targets DEST_NODE,SOURCE_NODE
```

Preview a copy, then submit it. A normal `cp` returns a job ID after startup;
`--foreground` waits for a terminal state.
Use `--verify` to compare SHA-256 hashes after the copy; this reads every
copied regular file again on both remotes.

```bash
"$build_dir/remote-xfer" plan SOURCE_LOCATION:path DEST_LOCATION:unique-destination
"$build_dir/remote-xfer" cp --dry-run SOURCE_LOCATION:path DEST_LOCATION:unique-destination
"$build_dir/remote-xfer" cp SOURCE_LOCATION:path DEST_LOCATION:unique-destination
"$build_dir/remote-xfer" cp --verify SOURCE_LOCATION:path DEST_LOCATION:another-unique-destination
"$build_dir/remote-xfer" jobs --executor DEST_NODE
"$build_dir/remote-xfer" status JOB_ID
"$build_dir/remote-xfer" logs JOB_ID --stream stderr
"$build_dir/remote-xfer" gc DEST_NODE --dry-run
```

Check the copy at the destination before removing any temporary test data.
`COMPLETED` means rsync exited successfully. With `--verify`, it also means
the source and destination manifests matched. See
[transfer semantics](docs/transfers.md) for `--contents`,
`--overwrite`, retry, and progress behavior.

### Renaming an existing development install

The executable and remote install path are now named `remote-xfer`. Run `setup`
again with the new binary before submitting another transfer. The new CLI still
reads an existing `~/.config/ssh-xfer/config.toml` or `SSH_XFER_CONFIG` when no
new config is selected. An executor with existing pre-rename job records keeps
using its old state directory, so those records remain visible after setup.
Fresh installations use `~/.local/state/remote-xfer/jobs`.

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
