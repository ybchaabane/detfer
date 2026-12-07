# Release and upgrade

Version tags publish static Linux amd64 and arm64 binaries to
[GitHub Releases](https://github.com/ybchaabane/detfer/releases) with a
`SHA256SUMS` file. CI runs the Go tests, race checks, vet, formatting check, and
both builds.

Before tagging, run the [remote checklist](manual-testing.md) with disposable
paths. Confirm completed jobs, matching independent hashes, and exact
test-file cleanup.

## Install

Download the archive for the controller's Linux architecture and the
`SHA256SUMS` file from the same release. Use the exact archive filename you
downloaded. This example uses the amd64 build of `v0.2.0`:

```bash
archive=detfer-v0.2.0-linux-amd64.tar.gz
grep -F "  $archive" SHA256SUMS | sha256sum -c - &&
  tar -xzf "$archive" &&
  ./detfer version
```

Keep your node and location configuration in
`~/.config/route-xfer/config.toml`.
Mark each node that should appear in the combined jobs view with
`executor = true`. Run `setup EXECUTOR --targets EXECUTOR,SOURCE --binary
./detfer` for a cross-node route, or `setup EXECUTOR --local-only --binary
./detfer` for a same-node-only executor. Then run the matching `doctor`.

## Upgrade and rollback

If you used the private preview, install the new `detfer` executable and
reuse your existing configuration. The config directory, `ROUTE_XFER_CONFIG`
override, and stored jobs still use the original route-xfer names.

Build or download the new controller binary, verify its checksum, and run
`setup` again for each executor. Setup installs the binary under an immutable
build identity and atomically switches the current link. Active jobs retain
their recorded runtime version; allow them to finish and confirm their state
before pruning unused versions. Run `doctor` and a dry-run preview after setup.

To roll back, run `setup` with the previous verified binary and repeat `doctor`.
Do not edit the executor's runtime symlink manually. `prune EXECUTOR` previews
eligible records and versions; `--apply` is the only mode that removes them.
