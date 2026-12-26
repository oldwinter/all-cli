# Changelog

All notable changes to `all-cli` are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.1.0] - 2026-12-27

First stable release of `all-cli`.

### Added

- **Status inventory, diagnostics, and context switching**:
  - Unified inventory across 50 tracked CLI tools grouped by category (`all-cli status`, `catalog`, `describe`, `current`, `report`, `diagnose`, `doctor`, `fix --dry-run`, `snapshot`, `diff`, `schema`, `completion`, `options`, `version`).
  - Dedicated read and switch subcommands for `kubectl` (context + namespace), `docker` (contexts plus dry-run `fix`/`update`), `gh`, `glab`, `argocd`, and `kargo`, alongside read-only context inspection for `aws`, `aliyun`, `wrangler`, `mise`, and `k9s`.
  - Filtering, triage, and scripting gates:
    - `status`: `--healthy-only`, `--unconfigured-only`, `--missing-only`, `--installed-only`, `--quiet`, `--summary-only`, `--ids`, `--sort attention`, and `--exit-code`.
    - `current`: `--unresolved-only`, `--summary-only`, `--ids`, `--markdown`, and `--exit-code`.
    - `diff`: `--details`, `--summary-only`, `--tools`, stdin `-`, and `--exit-code`.
    - `watch`: live context refresh loop with change highlighting, `--interval`, `--frames`, `--no-clear`, and `--offline`.
- **LingerX companion probing, `--offline` mode, and `v0.1` schema contract**:
  - Global `--offline` flag and `ALL_CLI_OFFLINE` environment variable (explicit `--offline` overrides the env var) for zero-network local inspection across `status`, `current`, `watch`, `guard`, `report`, `diagnose`, `doctor`, `fix`, `snapshot`, and per-tool commands.
  - Remote Sentry and PostHog telemetry sinks are suppressed in offline mode while local file sinks remain usable.
  - Additive `credential_storage` (`keychain`, `file`, `env`, `unknown`) reporting and legend entries without reading or printing plaintext tokens.
  - Deep local adapters for `linear`, `rclone`, and `obsidian`, plus new companion adapters for `orca`, `magpie`, and `herdr`.
  - Five self-contained bundled JSON Schemas printable offline via `all-cli schema <status|diagnostic|doctor-fix|fix-plan|snapshot-diff>`, with an additive-only forward compatibility guarantee within `v0.1`.
- **Multi-tool workflow profiles, directory guardrails, and cloud env helpers**:
  - `all-cli profile` (`list`, `show`, `use`, `use --dry-run`) to declare and switch coordinated contexts across `kubectl`, `docker`, `gh`, `glab`, `argocd`, and `kargo`.
  - `all-cli guard` to validate active contexts against directory-scoped `.all-cli.yaml` / `.all-cli.yml` rules (`require_installed`, `require_configured`, `require`, `forbid`, slash-aware wildcard patterns, sanitized terminal output, and benign exit code 1 on violations).
  - `all-cli aws env` and `all-cli aliyun env` to emit shell-safe (`sh`, `bash`, `zsh`, `fish`, `powershell`) profile export and `--unset` commands with local profile verification (`--no-verify`, `--json`).
- **Cross-platform Windows builds, CI, and stable release pipeline**:
  - Prebuilt release archives for `darwin`, `linux`, and `windows` on `amd64` and `arm64` (`.tar.gz` for macOS/Linux, `.zip` for Windows) plus `checksums.txt`.
  - Stable semantic-version tag (`vX.Y.Z`) GitHub Release publication with Homebrew tap updates (`oldwinter/homebrew-tap`), while `main` branch pushes remain prereleases that skip Homebrew uploads.
  - Dedicated `windows-latest` CI job (`test-windows`) alongside Ubuntu quality gates.

### Fixed

- Use POSIX `path.Base` instead of OS-dependent `filepath.Base` when parsing `SENTRY_DSN` URL paths so Windows does not bypass empty project ID validation.
- Fall back to `powershell` in `all-cli completion` on Windows when `SHELL` is unset, matching `aws env` / `aliyun env` auto-detection.
- Isolate `ALL_CLI_OFFLINE` across CLI unit tests and harden cross-platform test portability on Windows.

[0.1.0]: https://github.com/oldwinter/all-cli/releases/tag/v0.1.0
