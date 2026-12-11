# Security policy

detfer runs commands on remote machines over SSH and can forward your SSH
agent to the executor, so security reports are welcome.

## Reporting a vulnerability

Please report vulnerabilities privately through
[GitHub private vulnerability reporting](https://github.com/ybchaabane/detfer/security/advisories/new),
not in a public issue. Include the detfer version, the affected command, and
steps to reproduce. I will acknowledge the report as soon as I can and
coordinate a fix and disclosure with you.

## Supported versions

Only the latest release receives security fixes.

## Scope

Useful reports include command or argument injection on the controller or
executor, copies that escape a configured location root, exposure of the
forwarded SSH agent beyond the documented calls, and unsafe handling of host
keys or tool-owned files. The SSH servers, rsync, and the machines you
configure are outside detfer's control.
