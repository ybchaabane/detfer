# Configuration

The configuration is TOML with separate node and location definitions:

```toml
[nodes.gamma]
ssh = "transfer.gamma"
forward_agent = true

[locations.gamma-project]
type = "filesystem"
node = "gamma"
root = "/project/example"
```

Filesystem roots may use environment variables provided by the machine where
the transfer worker runs. This is useful on HPC systems that expose project
and scratch filesystems through variables such as `PROJECT`, `WORK`, or
`SCRATCH`:

```toml
[locations.gamma-project]
type = "filesystem"
node = "gamma"
root = "$PROJECT/example"

[locations.gamma-work]
type = "filesystem"
node = "gamma"
root = "${WORK}/ssh-xfer"
```

The controller does not expand these values. It sends the configured
expression to the executor, which expands it immediately before starting
rsync. An unset or empty variable fails the job rather than becoming an empty
path. Values are passed to rsync as arguments; they are never evaluated as a
shell command.

Environment variables are intentionally supported for filesystem roots, not
for arbitrary source or destination text. Paths supplied after the location
name remain ordinary relative paths.
