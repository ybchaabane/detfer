# Transfer semantics

Transfers are planned on the controller and executed on the selected remote
executor. The controller is not part of the bulk data path.

## Architecture

The controller is the machine where you run `detfer`. It may be Linux or
macOS. The executor is the Linux node that runs the copy and keeps the job
record. For a pull, that node is the destination. For a push, it is the
source. The source is the machine that holds the files being copied.

Control connections carry planning, setup, job status, and logs. Bulk data
moves only on the executor, from the source to the destination, or from the
source executor to the destination.

```mermaid
flowchart LR
  controller["Controller, Linux or macOS"]
  executor["Executor, Linux destination or source"]
  source["Source, SSH host"]

  controller -->|"SSH control"| executor
  executor -->|"SSH control, cross-node only"| source
  source -->|"rsync data, cross-node pull"| executor
```

A cross-node copy is a pull when the destination is an executor. The
destination authenticates to the source and runs rsync there. File data does
not pass through the controller.

```mermaid
sequenceDiagram
  participant C as Controller
  participant E as Executor
  participant S as Source
  C->>E: preview or submit over SSH
  E->>S: authenticate with forwarded agent
  E->>S: rsync pull
  S-->>E: file data
  C->>E: later status, logs, cancel, or retry
```

When only the source is an executor, the copy is a push. The source
authenticates to the destination and runs rsync there. File data still does
not pass through the controller.

```mermaid
sequenceDiagram
  participant C as Controller
  participant S as Source executor
  participant D as Destination
  C->>S: preview or submit over SSH
  S->>D: authenticate with forwarded agent
  S->>D: rsync push
  S-->>D: file data
  C->>S: later status, logs, cancel, or retry
```

When both locations are on the executor, rsync runs locally on that machine.
The controller still uses SSH to submit and inspect the job. No second-hop
SSH connection is opened.

```mermaid
flowchart LR
  controller["Controller"]
  executor["Executor"]
  controller -->|"SSH control"| executor
  executor -->|"local rsync"| executor
```

When both locations belong to the same executor, rsync runs locally there and
does not open a second-hop SSH connection. Source and destination paths that
overlap, including paths that overlap through symlinks, are rejected. A
cross-node source is resolved on the source host: environment roots expand
there, and a symlink that leaves the location root is rejected. The worker
repeats that check immediately before rsync starts and fails the job if the
resolved path changed. A push destination is resolved on the destination
host in the same way, and the worker repeats that destination check
immediately before rsync starts. A symlink swap after that recheck can still
race with rsync opening the path.

## Routes and reachability

The supported routes are same-node copies, direct pulls, pulls through a
configured jump node, and source-side pushes. A pull requires the destination
to open SSH to the source, either directly or through `proxy_jump`. A push
is used when only the source is marked `executor = true` and the destination
is not. The source then opens SSH to the destination and writes the files
there. If the destination is an executor, detfer keeps the destination pull
even when the source is also an executor. `setup` and `doctor` check the
second hop with the executor's managed SSH config.

For a push, install the runtime on the source:

```bash
detfer setup alpha --targets alpha,gamma --binary ./detfer-linux
detfer doctor alpha --targets alpha,gamma
detfer cp --verify alpha-work:run42 gamma-project:run42
```

The source needs `forward_agent = true` so its worker can authenticate to
the destination. The destination needs Linux, OpenSSH, and rsync. `doctor`
checks that the destination roots are writable. Job records stay on the
source executor.

If the destination cannot reach the source, an intermediate Linux executor
that can reach both sides can stage the copy as two ordinary jobs. The
intermediate host stores a full copy of the data:

```bash
detfer setup stage --targets stage,alpha --binary ./detfer-linux
detfer setup gamma --targets gamma,stage --binary ./detfer-linux
detfer cp --verify alpha-work:run42 stage-scratch:run42
detfer cp --verify stage-scratch:run42 gamma-project:run42
```

Wait for the first job to complete before submitting the second. Remove the
intermediate copy after the destination job finishes if that scratch space
should not be kept. Each job keeps its own record, preview, retry, and
optional SHA-256 verification. File data still stays off the controller.

When a jump node can forward TCP from the destination to the source, set
`proxy_jump` on the source instead of staging. The destination still pulls
from the source, and the jump does not store the files. A push can likewise
set `proxy_jump` on the destination when the source reaches that destination
through a jump. Staging remains the workaround when neither a direct hop nor
a jump hop is available.

## Copy modes

The default copies the source path itself:

```bash
detfer cp alpha-work:run42 gamma-project:run42
```

Use `--contents` when the source is a directory and only its contents should
be copied:

```bash
detfer cp --contents alpha-work:run42 gamma-project:run42
```

The tool does not implement deletion or synchronization. `--overwrite` only
allows rsync's normal merge/overwrite behavior when the destination already
exists:

```bash
detfer cp --overwrite alpha-work:run42 gamma-project:run42
```

Without `--overwrite`, a new submission fails before a worker is launched if
the destination exists. A failed, interrupted, cancelled, or
authentication-required job can still be retried so its partial transfer can
resume.

Submit and dry-run check that the executor runtime advertises `job.submit`.
A cross-node submit keeps the forwarded agent until the worker reports that
second-hop SSH has authenticated. The job stays `AUTHENTICATING` until then.
`cp` also accepts a small set of rsync options: `--exclude PATTERN` (repeatable),
`--bwlimit RATE`, `--compress`, and `--checksum`. Other rsync flags are not
passed through. These options require a runtime that advertises
`transfer.rsync.flags`; rerun `setup` after upgrading.
`AUTH_REQUIRED` is reserved for an explicit SSH authentication diagnostic;
connection loss and other rsync failures are reported as `FAILED` and remain
retryable.

## Previewing a transfer

`--dry-run` runs rsync on the executor with `--dry-run` and does not create a
persistent job. The preview also reports the source size and destination free
space when those values can be measured. A warning appears if free space is
smaller than the source size; submission is still allowed because excludes,
sparse files, and existing destination files can change the bytes written:

```bash
detfer cp --dry-run alpha-work:run42 gamma-project:run42
```

The preview reports executor-resolved paths, destination conflicts, exit code,
counts, and up to 200 proposed per-path additions, updates, or metadata changes.
`cp --dry-run --all` retrieves every page. JSON includes `preview_id`,
`expires_at`, `counts`, `changes`, `next_offset`, and `complete`. The executor
keeps a private preview record for one hour; later preview, page, GC, or prune
calls remove expired records. A failed dry run or unrecognized output is marked
incomplete rather than presented as a full change list. Destination
environment-root variables such as `$WORK` expand on the executor. Cross-node
source roots such as `$PROJECT` expand on the source host.

## Progress

Workers retain raw rsync stdout and stderr logs. They also best-effort parse
`rsync --info=progress2` output into job metadata. Progress is available in:

```bash
detfer status JOB
detfer status JOB --json
detfer wait JOB
detfer wait JOB --notify
detfer wait JOB --timeout 5m
detfer tui --executor gamma
```

`wait` polls until the job reaches a terminal state and exits nonzero unless
the job completed. `--timeout DURATION` stops waiting after that duration,
prints the current job, exits nonzero, and leaves the job running. `--notify`
sends a desktop notification with `notify-send` on Linux or Notification
Center on macOS when those tools are available. A timeout does not notify.

Without `--executor`, `jobs` and the TUI query nodes marked `executor = true`
in the local config. `jobs --json` returns an object with `jobs` and `errors`
arrays. If one executor is unavailable, reachable jobs are still returned,
the failed executor is identified, and the command exits nonzero. The TUI
shows the same partial-list warning and routes actions to each job's executor.

Some rsync versions or failures may not provide a total size; raw logs remain
the authoritative diagnostic output in that case.

## Terminal interface

Run `detfer tui` to see jobs from configured executor nodes, or
`detfer tui --executor NODE` to inspect one. While the TUI is open it reuses
one SSH master per executor; that socket is removed when the TUI exits. Use
arrow keys or PageUp and PageDown to select a job; Enter shows details and `l`
shows logs that refresh while the view stays open. Press `f` to
cycle the all, active, failed, and completed filters. `c` cancels and `R`
retries the selected job after an explicit confirmation. Press `q` to leave.

The logs view shows the last 64 KiB of stdout and stderr and refreshes that
tail while it stays open. If the store stopped recording at 10 MiB, the view
says the log was truncated.

Press `n` to start a transfer. Enter `LOCATION:path` for the source and
destination. Tab completes a location name from the local config when the
field has no colon yet; otherwise Tab moves to the next field. Space toggles
overwrite, contents, SHA-256 verification, compress, or checksum, and remains
ordinary text in a path, exclude, or bandwidth field. Exclude accepts
comma-separated rsync patterns. Bandwidth limit uses the same values as
`cp --bwlimit`. Enter on the last field runs a dry-run
preview. A successful, complete preview without a destination conflict can be
submitted with `s`, followed by `y` at the confirmation. Use PageUp and
PageDown to inspect every page of changes, `p` to refresh the preview, and
`e` or Escape to edit the transfer. Failed, incomplete, conflicting, or
expired previews cannot be submitted. The preview is advisory; submission
checks the destination again in case it changed.

When an executor is unavailable, the jobs view shows reachable jobs and an
error naming the unavailable executor. It does not present old jobs from that
executor as current state.

`COMPLETED` records a successful rsync exit. A detached job can be queried
through a new controller connection with `status JOB`, and its output is
available with `logs JOB`. `follow JOB` streams stdout and stderr, labeling
each chunk when both streams are shown. `--stream stdout` or `--stream stderr`
limits the output to one stream. `follow JOB --timeout DURATION` stops after
that duration, exits nonzero, and leaves the job running.

## Cancellation and stale jobs

`cancel JOB` sends TERM to the job's process group, waits for it to exit, and
uses KILL after a bounded grace period. The job reaches `CANCELLED` only after
that group exits. The partial destination stays in place for inspection or
`retry JOB`. The worker owns and reaps its verification SSH child.

`jobs` and `status` detect active records whose worker process has disappeared
or whose PID has been reused. The worker records the identities of its rsync
and verification SSH children. A vanished worker's process group is stopped
only when a matching recorded child still identifies that group; then the
job is marked `INTERRUPTED`. Retry refuses to start while an unidentified
process group remains, preventing overlapping copies to the same destination.
`gc NODE --dry-run` lists stale active records, orphaned process groups, and
verification socket directories without changing them; `gc NODE` attempts
safe cleanup. A group without a matching recorded child is left untouched.
GC does not delete partial destinations, completed job records, or installed
runtime versions.

## Retention

`prune NODE` previews terminal job records and unused installed runtime versions
older than 30 days. `prune NODE --apply` removes only the listed tool-owned
records and versions after rechecking eligibility. Pruning is never automatic.
It leaves source and destination data untouched. The current runtime is always
kept. Any active, unclean, or unreadable job record blocks runtime pruning;
records with an active process group or verification socket are kept for `gc`
and inspection.

## SHA-256 verification

Add `--verify` to hash copied files on both remotes after rsync exits:

```bash
detfer cp --verify source-work:run42 executor-work:run42
```

The worker remains in `VERIFYING` until the source and destination manifests
match. The manifest checks each source-relative path, regular-file SHA-256,
directory presence, and symlink target. Unrelated destination entries are
ignored because copies merge rather than delete. `status JOB --json` includes
the verified counts. A mismatch marks the job `FAILED`; the destination is
kept for inspection and retry.

Verification is opt-in because it reads all copied regular files again on
both remotes. The source needs GNU `find` and `sha256sum`. An authenticated
second-hop SSH session is opened before the controller disconnects and reused
for the post-copy source manifest. Keep the source stable through verification;
the tool does not create filesystem snapshots. `--dry-run` only previews the
copy and does not perform verification.
