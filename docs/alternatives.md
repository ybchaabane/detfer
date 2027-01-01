# Alternatives

`detfer` runs detached rsync copies over SSH. A Linux executor runs the
job, so the controller can disconnect. The destination pulls when it is an
executor; otherwise the source can push. The notes below compare that scope
with tools people often use for the same machines. They are not a ranking.

Sources: [rsync(1)](https://download.samba.org/pub/rsync/rsync.1),
[scp(1)](https://man.openbsd.org/scp.1),
[sftp(1)](https://man.openbsd.org/sftp),
[rclone](https://rclone.org/),
[rclone SFTP](https://rclone.org/sftp/),
[Globus transfer FAQ](https://docs.globus.org/faq/transfer-sharing/),
[Globus security FAQ](https://docs.globus.org/faq/security/),
[Globus transfer tutorial](https://docs.globus.org/guides/tutorials/manage-files/transfer-files/).

## rsync

rsync copies locally, to or from one remote host over a remote shell such
as SSH, or to or from an rsync daemon. It is known for sending only file
deltas. It does not copy between two remote hosts in one command, so a
copy between two SSH machines either passes through the local host or
runs from an attached session on one of them. A direct daemon connection
(`host::module` or `rsync://`) is not encrypted unless it is tunneled.

`detfer` starts rsync on the executor and keeps the controller off the
bulk path. It exposes a small set of rsync options and does not implement
`--delete` or a full mirror.

Use rsync directly for an attached copy, a daemon module, or flags
`detfer` does not pass through.

## scp and sftp

OpenSSH `scp` copies files over SSH and, since OpenSSH 9.0, uses SFTP by
default. A copy between two remote hosts goes through the local host
unless `-R` is set. `-R` runs `scp` on the origin host and needs that host
to authenticate to the destination. `sftp` is an interactive or batch
client for one SSH server.

These tools fit a short attached copy. They do not keep an executor-side
job record, preview, or later `status` check after the client exits.
`detfer` is aimed at that detached case, using rsync rather than SFTP.

## rclone

rclone manages files across cloud storage and standard protocols,
including SFTP and SMB. It can copy, sync, check, mount, and restart
transfers, and it can move data between providers without using local
disk when the backends support that.

Use rclone when the endpoints are cloud buckets, consumer drives, or a
mix of protocols. `detfer` only copies between configured SSH filesystem
locations and does not sync or delete.

## Globus

Globus Transfer moves files between collections hosted by Globus Connect
Server or Globus Connect Personal. The data channel is established
directly between the source and destination collections. The Globus
service supervises the task, retries failures, and by default verifies
checksums. Users authenticate through Globus identities. Site
administrators install and operate the collections.

Use Globus when the sites already provide collections, or when a managed
transfer service and sharing model are required. `detfer` needs only SSH
access and a Linux executor; it does not provide a hosted control
plane, guest collections, or sharing.

## Choosing a tool

| Need | Closer fit |
| --- | --- |
| Attached copy with full rsync flags | rsync |
| Short copy to or from one SSH host | scp or sftp |
| Cloud storage, sync, or mounts | rclone |
| Institution-managed collections and sharing | Globus |
| Detached SSH copy run by a Linux executor | detfer |
