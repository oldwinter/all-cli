# Deployment

`all-cli` deploys as a static-ish CLI binary built by GoReleaser and published through GitHub Actions. There is no server runtime or environment rollout.

## Local build

The binary entrypoint is `cmd/all-cli/main.go`. `justfile` defines `just build`, which builds `./cmd/all-cli` to `./all-cli`.

## CI

`.github/workflows/ci.yml` runs on pull requests and pushes to `main`. The `test` job on Ubuntu performs checkout, Go setup from `go.mod`, tidy verification, `gofmt`, repository policy checks, `go vet ./...`, `go test ./...`, race tests, three-pass stability checks, coverage floor enforcement, and `golangci-lint`. The `test-windows` job runs `go vet ./...`, Windows binary build, and `go test ./...` on `windows-latest`.

## Release

`.github/workflows/release.yml` runs on pushes to `main` and on stable semver tags matching `v[0-9]+.[0-9]+.[0-9]+`:

- Pushes to `main` verify tidy state and tests, create an annotated prerelease tag `v0.0.0-${GITHUB_RUN_NUMBER}.${GITHUB_RUN_ATTEMPT}.${short_sha}`, and run GoReleaser with `--skip=homebrew` (backed by `.goreleaser.yaml` `skip_upload: auto`).
- Stable semver tags (for example `v0.1.0`) skip auto-tagging, run GoReleaser directly on the tag, assert `isPrerelease == false`, and update `Formula/all-cli.rb` in `oldwinter/homebrew-tap` (`brew install oldwinter/tap/all-cli`).

`.goreleaser.yaml` builds `darwin`, `linux`, and `windows` artifacts for `amd64` and `arm64` with `CGO_ENABLED=0`. It packages four Darwin/Linux `.tar.gz` archives (`all-cli_{{ .Version }}_{{ .Os }}_{{ .Arch }}.tar.gz`), two Windows `.zip` archives (`all-cli_{{ .Version }}_windows_{{ .Arch }}.zip`), and `checksums.txt`.

Those six archives are the GitHub Releases install path. `go install github.com/oldwinter/all-cli/cmd/all-cli@latest` and `just install` / `go build ./cmd/all-cli` are the module and source paths. Copy-paste install examples for macOS, Linux, and Windows are in [README.md](../README.md#install).

## Integration points

Release metadata injects version, commit, and date into variables declared in `internal/cli/root.go` and used by `internal/cli/version.go`. Local validation commands are covered in [tooling](how-to-contribute/tooling.md).
