# Configuration

Create a starter file with `detfer config init`, then validate it with
`detfer config check`. `$DETFER_CONFIG` overrides the default path. Otherwise
the file is `$XDG_CONFIG_HOME/detfer/config.toml` or
`~/.config/detfer/config.toml` on both Linux and macOS. `detfer config`
prints the path in use. On macOS, if that file is absent and
`~/Library/Application Support/detfer/config.toml` exists, detfer keeps
using the older file.

The configuration is TOML with separate node and location definitions.
`detfer` reads the subset used by this file: `[nodes.name]` and
`[locations.name]` tables, quoted strings, booleans, and `#` comments.
Unquoted strings, arrays, inline tables, and dotted keys are rejected.

```toml
[nodes.gamma]
ssh = "transfer.gamma"
forward_agent = true
executor = true
public_key = "~/.ssh/id_ed25519_gamma.pub"

[nodes.alpha]
ssh = "alpha"
public_key = "~/.ssh/id_ed25519_alpha.pub"

[locations.gamma-project]
type = "filesystem"
node = "gamma"
root = "/project/example"

[locations.alpha-work]
type = "filesystem"
node = "alpha"
root = "/work/example"
```

Set `executor = true` on nodes that should appear in the combined `jobs` list
and TUI. Source-only nodes leave it false. Any configured node can still be
queried explicitly with `--executor NODE`.

A cross-node pull uses the destination as the executor. That node needs
`forward_agent = true` so its worker can authenticate to the source. If the
destination is not an executor and the source is, detfer pushes from the
source instead. The source then needs `forward_agent = true` so its worker
can authenticate to the destination. If the destination is an executor,
detfer keeps the pull even when the source is also an executor. A same-node
copy does not need agent forwarding. `setup --local-only` and
`doctor --local-only` do not require a local SSH agent.
`public_key` selects an identity already loaded in the controller's SSH agent;
only the public key is installed on the executor. `setup` also needs verified
host-key records for its targets in the controller's `~/.ssh/known_hosts`.
Omitting `forward_agent` defaults to false and makes cross-node `plan` reject
the route and `doctor` fail its second-hop checks.

Set `proxy_jump` on a source node when the destination must reach that source
through another configured node. A push can set `proxy_jump` on the
destination when the source reaches that destination through a jump. The
value is the jump node's name, not an SSH alias. `setup` and `doctor` install
the jump host with the other targets, even when `--targets` does not list it.
The executor still copies directly with the other host; the jump forwards TCP
and does not store the files. The jump host needs SSH forwarding, a verified
host key on the controller, and its identity in the forwarded agent. A jump
node does not need `executor = true` or the source copy tools.

```toml
[nodes.jump]
ssh = "jump.example"
public_key = "~/.ssh/id_ed25519_jump.pub"

[nodes.alpha]
ssh = "alpha"
proxy_jump = "jump"
public_key = "~/.ssh/id_ed25519_alpha.pub"
```

`doctor` expands each relevant location root on its owning host. Roots on the
executor must exist and be writable. Roots on a selected second-hop source
must exist and be readable. For a push, `doctor` also checks that the
destination roots are writable.

The TUI reuses one SSH master per executor for as long as that TUI process
runs. The control socket is private to the process and is removed when the TUI
exits. CLI polls still open a new session each time. Previews, submissions,
and retries still disable multiplexing because they forward the agent.

The agent is forwarded only for `setup`, `doctor`, previews, submissions and
retries, and not while `status`, `logs`, `jobs` or the TUI poll a job. While it
is forwarded, anyone with root on the executor can use every key in the agent.
To limit that, load only the source key, or require confirmation or restrict
where it can be used:

```bash
ssh-add -c ~/.ssh/id_ed25519_alpha    # confirm each use
# Only usable to reach gamma, and from gamma to alpha (OpenSSH 8.9+ on both).
ssh-add -h gamma -h 'gamma>alpha' ~/.ssh/id_ed25519_alpha
```

`-h` matches host names from `known_hosts`, not SSH aliases.

Node and location names may contain letters, digits, `_` and `-`. SSH aliases
may also contain `.` and `@`, and must not start with `-`. Nodes accept `ssh`,
`public_key`, `forward_agent`, `executor`, and `proxy_jump`. Filesystem
locations accept `type`, `node`, and `root`.

Filesystem roots may use environment variables provided by the machine that
owns the location. This is useful on HPC systems that expose project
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
root = "${WORK}/detfer"
```

The controller does not expand these values. It sends the configured
expression to the executor. The destination root expands on the executor.
A cross-node source root expands on the source host, which also checks that
the resolved path stays inside that root. An unset or empty variable fails
the job rather than becoming an empty path. Values are passed to rsync as
arguments; they are never evaluated as a shell command.

Environment variables are intentionally supported for filesystem roots, not
for arbitrary source or destination text. Paths supplied after the location
name remain ordinary relative paths.

## Example configurations

These examples use placeholder SSH aliases and paths. Matching files are in
[`examples/`](../examples/). Replace aliases and roots with values that
already work from the controller. The executor must be Linux. For a pull
that is the destination; for a push it is the source. `doctor` expands each
location root on its owning host, so
HPC variables such as `$PROJECT` must be set there.

### HPC cluster

Use the cluster SSH alias that reaches a login node. Prefer project or work
roots that the executor can write. The destination needs `forward_agent`
when it pulls from another cluster. If only the source is an executor, that
source needs `forward_agent` so it can push.

```toml
[nodes.cluster-a]
ssh = "cluster-a-login"
forward_agent = true
executor = true
public_key = "~/.ssh/id_ed25519_cluster_a.pub"

[nodes.cluster-b]
ssh = "cluster-b-login"
public_key = "~/.ssh/id_ed25519_cluster_b.pub"

[locations.cluster-a-project]
type = "filesystem"
node = "cluster-a"
root = "$PROJECT/runs"

[locations.cluster-b-work]
type = "filesystem"
node = "cluster-b"
root = "$WORK/datasets"
```

```bash
detfer setup cluster-a --targets cluster-a,cluster-b --binary ./detfer-linux
detfer doctor cluster-a --targets cluster-a,cluster-b
detfer cp --dry-run cluster-b-work:run42 cluster-a-project:run42
```

### Storage server

A Linux storage host can be the executor for pulls from another server.

```toml
[nodes.store]
ssh = "store.example"
forward_agent = true
executor = true
public_key = "~/.ssh/id_ed25519_store.pub"

[nodes.files]
ssh = "files.example"
public_key = "~/.ssh/id_ed25519_files.pub"

[locations.store-archive]
type = "filesystem"
node = "store"
root = "/srv/archive"

[locations.files-home]
type = "filesystem"
node = "files"
root = "/srv/share"
```

### NAS

A NAS can be a source when it offers SSH, rsync, and the other source tools
listed in the README. Many NAS appliances are not Linux executors: `setup`
requires a Linux executor with `flock`. Pull from the NAS onto a Linux
executor instead of installing the runtime on the appliance. A Linux
executor can also push onto a NAS that accepts SSH and rsync.

```toml
[nodes.linux-store]
ssh = "linux-store"
forward_agent = true
executor = true

[nodes.nas]
ssh = "nas"
public_key = "~/.ssh/id_ed25519_nas.pub"

[locations.linux-inbox]
type = "filesystem"
node = "linux-store"
root = "/srv/inbox"

[locations.nas-share]
type = "filesystem"
node = "nas"
root = "/share/data"
```

### Same machine

Two locations on one Linux host need only the controller-to-executor SSH
connection. Agent forwarding is unnecessary. The controller may still be a
different machine, including macOS. The executor itself must be Linux.

```toml
[nodes.workstation]
ssh = "workstation"
executor = true

[locations.scratch]
type = "filesystem"
node = "workstation"
root = "/scratch/user"

[locations.archive]
type = "filesystem"
node = "workstation"
root = "/archive/user"
```

```bash
detfer setup workstation --local-only --binary ./detfer-linux
detfer doctor workstation --local-only
detfer cp scratch:run42 archive:run42
```
