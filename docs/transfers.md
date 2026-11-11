# Transfer semantics

Transfers are planned on the controller and executed on the selected remote
executor. The controller is not part of the bulk data path.

## Copy modes

The default copies the source path itself:

```bash
ssh-xfer cp alpha-work:run42 gamma-project:run42
```

Use `--contents` when the source is a directory and only its contents should
be copied:

```bash
ssh-xfer cp --contents alpha-work:run42 gamma-project:run42
```

The tool does not implement deletion or synchronization. `--overwrite` only
allows rsync's normal merge/overwrite behavior when the destination already
exists:

```bash
ssh-xfer cp --overwrite alpha-work:run42 gamma-project:run42
```

Without `--overwrite`, a new submission fails before a worker is launched if
the destination exists. Retrying a failed or authentication-required job is
still allowed so partial transfers can resume.

## Previewing a transfer

`--dry-run` runs rsync on the executor with `--dry-run` and does not create a
persistent job:

```bash
ssh-xfer cp --dry-run alpha-work:run42 gamma-project:run42
```

The preview reports the executor-resolved paths, destination existence, rsync
output, and exit code. Environment-root variables such as `$PROJECT` and
`$WORK` are expanded on the executor, where they are defined.

## Progress

Workers retain raw rsync stdout and stderr logs. They also best-effort parse
`rsync --info=progress2` output into job metadata. Progress is available in:

```bash
ssh-xfer status JOB
ssh-xfer status JOB --json
ssh-xfer tui --executor gamma
```

Some rsync versions or failures may not provide a total size; raw logs remain
the authoritative diagnostic output in that case.

`COMPLETED` records a successful rsync exit. The brief `VERIFYING` state does
not currently compare source and destination checksums; verify important
copies independently. A detached job can be queried through a new controller
connection with `status JOB`, and its output is available with `logs JOB`.
