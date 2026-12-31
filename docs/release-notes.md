# detfer v0.3.1

This release upgrades `golang.org/x/text` to close
[CVE-2026-56852](https://github.com/ybchaabane/detfer/security/dependabot/1).
The module is an indirect TUI dependency. Versions before 0.39.0 can hang
while normalizing invalid UTF-8.

Download a static Linux or macOS archive and verify it against `SHA256SUMS`.
See the [README](https://github.com/ybchaabane/detfer#quickstart) for setup
and the [upgrade guide](https://github.com/ybchaabane/detfer/blob/main/docs/release.md)
if you already run an older version. Run `setup` again on each executor after
upgrading.
