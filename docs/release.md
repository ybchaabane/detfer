# Release and upgrade

Version tags publish static Linux and macOS amd64 and arm64 binaries to
[GitHub Releases](https://github.com/ybchaabane/detfer/releases) with a
`SHA256SUMS` file. CI runs the Go tests, race checks, vet, formatting check,
disposable SSH integration tests, and those builds. The macOS archives are
controller binaries. Executors remain Linux, and `setup --binary` must upload
a Linux build.

Before tagging, run the [remote checklist](manual-testing.md) with disposable
paths. Confirm completed jobs, matching independent hashes, and exact
test-file cleanup.

## Install

Download the archive for the controller's operating system and architecture
and the `SHA256SUMS` file from the same release. Use the exact archive
filename you downloaded. This example uses the Linux amd64 build of `v0.4.0`:

```bash
archive=detfer-v0.4.0-linux-amd64.tar.gz
grep -F "  $archive" SHA256SUMS | sha256sum -c - &&
  tar -xzf "$archive" &&
  ./detfer version
```

On macOS, verify with `shasum -a 256 -c` instead of `sha256sum -c`. A macOS
controller also needs a Linux archive that matches the executor architecture;
`setup --binary` uploads that Linux build.

Release archives from a tagged CI build also have GitHub artifact
attestations. After downloading an archive, verify its provenance with the
GitHub CLI:

```bash
gh attestation verify detfer-v0.4.0-linux-amd64.tar.gz \
  --repo ybchaabane/detfer \
  --signer-workflow ybchaabane/detfer/.github/workflows/ci.yml
```

Verify `SHA256SUMS` the same way, then check the archive against that file.
Attestations are produced only for tagged releases.

Run `detfer config` to print the config path. The default is
`~/.config/detfer/config.toml`, or `$XDG_CONFIG_HOME/detfer/config.toml`
when that variable is set. `$DETFER_CONFIG` overrides the default. Mark
each node that should appear in the combined
jobs view with `executor = true`. Run `setup EXECUTOR --targets
EXECUTOR,SOURCE --binary ./detfer-linux` for a cross-node route, or
`setup EXECUTOR --local-only --binary ./detfer-linux` for a same-node-only
executor. Then run the matching `doctor`.

## Packages

Homebrew and AUR recipes live in this repository. They are not published to a
tap or to the AUR yet.

- [`packaging/homebrew/detfer.rb`](../packaging/homebrew/detfer.rb) installs
  the matching release archive and generates shell completions when the
  packaged binary provides `detfer completion`.
- [`packaging/aur/detfer-bin`](../packaging/aur/detfer-bin) is an AUR
  `-bin` recipe for the Linux release archives.

After a new release, run `scripts/update-packages.sh VERSION` to refresh the
recipe versions and checksums. Other channels such as Nix or distribution
packages would need their own maintainers; the release archives remain the
supported install path.

## Completions

```bash
detfer completion bash > ~/.local/share/bash-completion/completions/detfer
detfer completion zsh > ~/.zfunc/_detfer
detfer completion fish > ~/.config/fish/completions/detfer.fish
```

The generated scripts complete commands, flags, and configured node and
location names from the local config file. They do not query executors for
job IDs.

## Upgrade and rollback

If you used an earlier build, move the old `route-xfer` config directory to
`~/.config/detfer`. If you overrode the config path, set `DETFER_CONFIG`
instead of `ROUTE_XFER_CONFIG`. macOS controllers that already created
`~/Library/Application Support/detfer/config.toml` can keep that file, or
move it to `~/.config/detfer/config.toml`.
Then install the new `detfer` executable and
run `setup` again so each executor uses the detfer runtime paths. Jobs stored
under the old route-xfer state directory are not reused.

Build or download the new controller binary, verify its checksum, and run
`setup` again for each executor. Setup installs the binary under an immutable
build identity and atomically switches the current link. Active jobs retain
their recorded runtime version; allow them to finish and confirm their state
before pruning unused versions. Run `doctor` and a dry-run preview after setup.

To roll back, run `setup` with the previous verified binary and repeat `doctor`.
Do not edit the executor's runtime symlink manually. `prune EXECUTOR` previews
eligible records and versions; `--apply` is the only mode that removes them.
