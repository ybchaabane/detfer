# Configuration

Create a starter file with `detfer config init`, then validate it with
`detfer config check`. The default path is `~/.config/detfer/config.toml`, or
`$DETFER_CONFIG` when that variable is set.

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

The destination node is the executor. For a cross-node route, it needs
`forward_agent = true` so its worker can authenticate to the source. A
same-node copy does not need agent forwarding. `setup --local-only` and
`doctor --local-only` do not require a local SSH agent.
`public_key` selects an identity already loaded in the controller's SSH agent;
only the public key is installed on the executor. `setup` also needs verified
host-key records for its targets in the controller's `~/.ssh/known_hosts`.
Omitting `forward_agent` defaults to false and makes cross-node `plan` reject
the route and `doctor` fail its second-hop checks.

`doctor` expands each relevant location root on its owning host. Roots on the
executor must exist and be writable. Roots on a selected second-hop source
must exist and be readable.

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
may also contain `.` and `@`, and must not start with `-`. Filesystem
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
