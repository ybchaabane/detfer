# Demo recording

`record.sh` starts two local OpenSSH daemons named `alpha` and `gamma`, installs
the current checkout on `gamma`, and records a real TUI transfer with VHS.

The environment uses generic node names and an isolated home under
`/tmp/detfer-demo`. It does not read or change the controller's normal SSH
config.

Requirements: Go, OpenSSH, rsync, `flock`, VHS, `ttyd`, and `ffmpeg`.
If headless Chromium cannot start its sandbox, `record.sh` sets
`VHS_NO_SANDBOX=1`.

```bash
docs/demo/record.sh
```

The tape is `demo.tape`. The rendered asset is `docs/demo.gif`.
