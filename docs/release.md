# Release and upgrade

The first release publishes static Linux amd64 and arm64 binaries from a
version tag in the private repository. CI runs the Go tests, race checks,
vet, formatting check, and both builds. A tag publishes archives and
`SHA256SUMS` in a private GitHub release.

Before tagging, run the [remote checklist](manual-testing.md) with disposable
paths. Confirm completed jobs, matching independent hashes, exited process
groups, and exact test-file cleanup. Also check the current tracked files,
reachable Git history, and commit messages for private names, paths, keys, and
tokens using a local policy kept outside the repository. Do not add private
test configuration or policy patterns to Git.

## Install

Download the archive for the controller's Linux architecture and `SHA256SUMS`
from the private release. Verify the archive before extracting it:

```bash
sha256sum -c --ignore-missing SHA256SUMS
tar -xzf route-xfer-v0.1.0-linux-amd64.tar.gz
./route-xfer version
```

Use `linux-arm64` instead on an arm64 controller. Keep your node and location
configuration in `~/.config/route-xfer/config.toml`, outside the repository.
Mark each node that should appear in the combined jobs view with
`executor = true`. Run `setup EXECUTOR --targets EXECUTOR,SOURCE --binary
./route-xfer` for a cross-node route, or `setup EXECUTOR --local-only --binary
./route-xfer` for a same-node-only executor. Then run the matching `doctor`.

## Upgrade and rollback

Build or download the new controller binary, verify its checksum, and run
`setup` again for each executor. Setup installs the binary under an immutable
build identity and atomically switches the current link. Active jobs retain
their recorded runtime version; allow them to finish and confirm their state
before pruning unused versions. Run `doctor` and a dry-run preview after setup.

To roll back, run `setup` with the previous verified binary and repeat `doctor`.
Do not edit the executor's runtime symlink manually. `prune EXECUTOR` previews
eligible records and versions; `--apply` is the only mode that removes them.
