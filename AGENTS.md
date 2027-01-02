# AGENTS.md

`all-cli` is a Go CLI that inspects and diagnoses the contexts of other CLI tools (kubectl, docker, gh, …). It has no runtime services; `just --list` is the command surface.

## Layout

- `internal/cli/`: Cobra wiring only; constructors are `new<Name>Command`.
- `internal/tools/<tool>/adapter.go`: all tool-specific detection, config, and current-context logic, registered in `internal/tools/registry.go`.
- `internal/diagnose/`: diagnostics, dry-run fix plans, snapshot diffs.
- `internal/profile/`: declarative multi-tool workflow profile loading, planning, and switching.
- `internal/guard/`: directory `.all-cli.yaml` context guardrail discovery, rule evaluation, and output sanitization.
- `schemas/`: self-contained JSON schemas for machine-readable reports. When a JSON struct in `internal/model/` changes, update its schema and run `go test ./internal/model/... ./schemas/...`.
- `dist/` is GoReleaser output.

## Gates

- `just ci` is the CI-equivalent gate (tidy, fmt, policy, vet, tests, 80% coverage floor, complexity ≤19, duplication); `just check` adds race and three-pass stability runs. Run `just check` before a PR.
- `just policy` also checks this file: every `just <recipe>` named here must exist in `justfile`, and every local link must resolve.
- A `just test-stability` failure is a flaky-test defect, never retryable noise.
- The justfile runs Go through a platform-appropriate command: `env -u GOROOT -u GOTOOLDIR go` on POSIX and `go.exe` on Windows, where the POSIX wrapper is unavailable. Use `just go-env` for toolchain mismatches.

## Machine-readable reports

Every `--json` report has a bundled schema, printable offline with `just run schema <name>`:

- `status` — `all-cli status --json`, `all-cli snapshot --json`, and per-tool `all-cli <tool> status --json`
- `diagnostic` — `all-cli diagnose --json`, `all-cli doctor --json`
- `doctor-fix` — `all-cli doctor --fix --json`
- `fix-plan` — `all-cli fix --dry-run --json`, `all-cli docker fix --dry-run --json`
- `snapshot-diff` — `all-cli diff <a> <b> --json`

Each schema is self-contained, so `all-cli schema <name> > file.json` can be validated offline without the sibling files. Schema `v0.1` changes must remain additive-only (optional fields only, no breaking renames or removals).

## Behavior rules

- Fix commands are dry-run first: `fix` never mutates CLI configuration, `doctor --fix` installs only after a reviewed dry-run, `docker update` only pulls images (no stop, recreate, prune, or context switch).
- Offline mode (`--offline` / `ALL_CLI_OFFLINE`) must never invoke network/daemon checks or emit remote telemetry requests.
- Shell-outs go through `internal/execx` with configured timeouts.
- Never print or depend on plaintext tokens.
- Commit subjects use `<type>: <summary>`; PRs show sample CLI output when output changes.

## Enforced guardrails

Every recurring defect class is enforced structurally by types, tests, or `just policy` (`internal/repopolicy/`):

| Invariant | Enforcement |
| --- | --- |
| All external commands route through `internal/execx` | `just policy` (`no-raw-os-exec`) |
| Parameterized adapter commands validate against flag injection | `just policy` (`cli-arg-validation`) + `execx.ValidateArg` |
| Tool failures preserve causes and fatal exec errors (`exec.ErrNotFound`) | `just policy` (`no-raw-stderr-on-err`, `fatal-exec-err-not-found`) + `execx.IsFatalExecErr` |
| Runnable Cobra commands declare `Args` explicitly | `just policy` (`cobra-explicit-args`) |
| Machine-readable JSON emits `[]` instead of `null`, and snapshot diffs normalize nil/empty | `just policy` (`json-no-nil-slice-literal`, `no-deepequal-snapshot-diff`) |
| In-memory line parsing and JSON presence checks avoid 64 KiB caps and string scraping | `just policy` (`no-scanner-on-string`, `no-naive-json-presence-check`, `no-lossy-float-to-uint`) + `execx.HasJSONValue` |
| Tables align on display width (CJK-safe) | `just policy` (`no-raw-tabwriter`) + `internal/output.NewTabWriter` |
| Remote telemetry sends closed-vocabulary `ErrorClass` only and drains HTTP bodies | Compile-time `telemetry.ErrorClass` + `just policy` (`telemetry-no-raw-error-send`, `telemetry-body-drain`) |
| Stateless registry closures, non-aliasing slice filters, and safe test env isolation | `just policy` (`registry-stateless-closures`, `no-inplace-param-reslice`, `test-no-raw-os-setenv`) + `just test-race` |
| Cross-platform paths (`os.DevNull`, `path.*` for URLs) and CI gate integrity | `just policy` (`no-hardcoded-devnull`, `no-filepath-on-url-path`, `merge-conflict-marker`, `ci-no-continue-on-error`, `coverage-coverpkg`) |
