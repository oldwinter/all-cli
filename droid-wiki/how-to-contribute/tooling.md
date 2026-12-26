# Tooling

Development tooling is small and Go-focused. The repo does not require Docker, databases, or running services.

## justfile

`justfile` defines local automation. Names below match recipes in that file:

| Recipe | Purpose |
| --- | --- |
| `just ci` | `verify-tidy`, `fmt-check`, `policy`, `vet`, `test`, `coverage-check`, `lint`. |
| `just check` | `ci` plus race tests and three-pass stability tests. |
| `just build` | Builds `./all-cli` from `./cmd/all-cli`. |
| `just install` | `go install ./cmd/all-cli` into `GOBIN` or `GOPATH/bin`. |
| `just run ...` | Runs the CLI from source. |
| `just smoke` | Builds, prints version, and runs a status sanity check. |
| `just policy` | File-size, debt-marker, and `AGENTS.md` freshness checks. |
| `just release-check` | Validates `.goreleaser.yaml`. |
| `just release-snapshot` | Dry-run release artifacts. |

## CI

`.github/workflows/ci.yml` runs the `test` job on Ubuntu (tidy verification, `gofmt`, policy, `go vet`, `go test`, race tests, three-pass stability, coverage floor, and `golangci-lint`) and `test-windows` on `windows-latest` (`go vet`, Windows binary build, and `go test`).

## Release tooling

`.github/workflows/release.yml` runs on `main` pushes (generated prerelease tag with `--skip=homebrew`) and on stable `vX.Y.Z` tags (stable release + Homebrew tap update). `.goreleaser.yaml` builds `darwin`/`linux`/`windows` `amd64`/`arm64` binaries (`.tar.gz` for macOS/Linux, `.zip` for Windows), writes `checksums.txt`, and publishes a Homebrew formula on stable tags.

## Lint config

`.golangci.yml` configures golangci-lint v2 behavior and errcheck exclusions for common writer calls.

For runtime and library dependencies, see [dependencies](../reference/dependencies.md).
