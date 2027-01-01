# Manual test with real SSH remotes

Use two remotes that you can already reach from the controller. The usual
route makes the destination the executor; it must be able to SSH to the
source with a forwarded agent, either directly or through a configured
`proxy_jump` node. If only the source is an executor, the same commands push
from the source instead, and the source must be able to SSH to the
destination. This procedure uses a small existing source file and a unique
new destination. It does not modify the source. If neither side can reach
the other, stage the copy through an intermediate executor as described in
[routes and reachability](transfers.md#routes-and-reachability).

## Prepare

1. Confirm both SSH aliases work from the controller, their host keys are in
   `~/.ssh/known_hosts`, and the required keys are loaded in `ssh-agent`.
2. Create a config with your own aliases, public key paths, and writable roots.
   Keep personal paths in your local config, outside this repository. Save it
   as `$HOME/.config/detfer/config.toml`, or another path you will export
   below. For example:

   ```toml
   [nodes.source]
   ssh = "SOURCE_SSH_ALIAS"
   public_key = "~/.ssh/SOURCE_PUBLIC_KEY.pub"

   [nodes.executor]
   ssh = "EXECUTOR_SSH_ALIAS"
   public_key = "~/.ssh/EXECUTOR_PUBLIC_KEY.pub"
   forward_agent = true

   [locations.source-test]
   type = "filesystem"
   node = "source"
   root = "/ABSOLUTE/SOURCE/TEST/ROOT"

   [locations.executor-test]
   type = "filesystem"
   node = "executor"
   root = "/ABSOLUTE/EXECUTOR/TEST/ROOT"
   ```

3. In the same shell, set `DETFER_CONFIG` to that file and build a static
   binary into a new temporary directory:

   ```bash
   export DETFER_CONFIG="$HOME/.config/detfer/config.toml"
   build_dir=$(mktemp -d)
   CGO_ENABLED=0 go build -o "$build_dir/detfer" .
   "$build_dir/detfer" setup executor --targets executor,source --binary "$build_dir/detfer"
   "$build_dir/detfer" doctor executor --targets executor,source
   ```

## Copy and inspect

Pick a readable file relative to the source root. Choose a unique destination
name below the executor root and confirm it does not exist. Replace `FILE` and
`UNIQUE_DESTINATION` in these commands:

```bash
"$build_dir/detfer" plan source-test:FILE executor-test:UNIQUE_DESTINATION
"$build_dir/detfer" cp --dry-run source-test:FILE executor-test:UNIQUE_DESTINATION
"$build_dir/detfer" cp source-test:FILE executor-test:UNIQUE_DESTINATION
"$build_dir/detfer" cp --verify source-test:FILE executor-test:ANOTHER_UNIQUE_DESTINATION
```

The last command prints a job ID. After it exits, run a new CLI process in the
same shell to check the persisted job:

```bash
"$build_dir/detfer" status JOB_ID
"$build_dir/detfer" logs JOB_ID --stream stderr
"$build_dir/detfer" logs JOB_ID --stream stdout
```

Wait for `COMPLETED`, then compare SHA-256 hashes of the exact source and
destination paths using `sha256sum` on each remote. Check that the destination
is the unique path you chose. Remove only that test destination after the
hashes match. The job record remains available for later inspection.

For a directory check, create a disposable source tree with a file, an empty
directory, and a symlink. Submit it with `--verify` to a unique destination,
then repeat with `--verify --contents` and a different unique destination.
Check the verification counts and the resulting directory layouts before
removing the disposable tree and both destinations.

## Optional recovery exercise

Use a disposable larger source file and another unique destination if you
want to observe `RUNNING` after the submit command exits. Query the job from a
fresh controller process while it is active. Run `cancel JOB`, confirm that
the job process group exited, then run `retry JOB` and wait for `COMPLETED`.
Compare independent source and destination checksums before removing the exact
test paths. `gc EXECUTOR --dry-run` should report any stale records or
verification sockets without changing them. This procedure does not simulate
a machine crash, network failure, quota exhaustion, or permission denial.

## Permission failure check

Create a uniquely named source file and a uniquely named destination directory
under disposable paths you own. Make only that destination directory
non-writable, then submit a copy to a new child path. Check that the job reaches
`FAILED`, retains any partial data, and leaves no running worker process group.
Restore write permission on the exact test directory, retry, and verify the
result with independent hashes. Remove only the uniquely named source and
destination test paths. Do not alter permissions on an existing work directory.

## Same-node copy

Configure two filesystem locations on one executor node. Install with
`setup NODE --local-only --binary PATH` and check with `doctor NODE --local-only`.
Preview a copy to a unique sibling destination, then run it with `cp --verify`.
The plan should report `local`, and the job should complete without a
verification SSH socket. Compare independent hashes before removing only the
disposable source and destination. A destination inside the source, an ancestor
of it, or an equivalent path through a symlink must be rejected.

## Terminal interface check

With a configured executor, start `detfer tui --executor NODE`. Check the
jobs list, move through it with arrow keys and PageUp/PageDown, and open one
job with Enter. Escape returns to the list; `l` opens its logs from there.
Escape returns from logs. This is read-only.

For a transfer check, use a small disposable source file and a unique new
destination under locations you own. Press `n`, enter the two `LOCATION:path`
references, enable SHA-256 verification with Space on its option, and run the
preview. Check the exact resolved paths and proposed changes. Press `s`, then
`y` to submit. The new job becomes selected. Confirm it reaches `COMPLETED`,
compare independent hashes
of the exact source and destination files, and remove only those disposable
files. Use `q` to quit the TUI. Leave cancel and retry testing for a separate
disposable long-running job; never select an existing work job for that check.
