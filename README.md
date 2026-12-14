# klepkg

`klepkg` is a container-native build and packaging tool. It validates a bundle,
resolves packages across build targets, and generates a deterministic Makefile
that builds named artifacts with Podman. Package recipes do not depend on a
distribution's native packaging format.

The name comes from *kleptomania* — an irresistible urge to take things — but
with a packaging twist: when you see a tool, library, source tree, or data file,
klepkg gives you the undeniable urge to package it.

## Commands

Run these on the host from a bundle root, or pass `--root <dir>`:

```sh
klepkg init [--update]          # materialize repositories and write the lock
klepkg configure [--defaults]   # collect environment values
klepkg check                    # validate offline; no writes or Podman
klepkg generate                 # validate and write generated/Makefile
klepkg --version
```

`check` and `generate` share one loader and resolver. `generate` writes through
a temporary file and leaves the previous Makefile untouched on failure.

## Bundle files

- `bundle.yaml` — package references, enabled targets, default target
- `bootstrap.mk` — tool version, release URL, and per-architecture hashes
- `targets.yaml` — platform and pinned base image per target
- `repositories.yaml` / `repositories.lock` — external package repositories
- `configure.yaml` — environment-variable definitions (no secret values)
- `packages/` — optional bundle-local packages

`bundle.yaml` `packages` is the exhaustive set of packages in the build plan.
Build dependencies are not selected automatically: every transitive dependency
must also be listed. Packages present in a repository but omitted from the bundle
are ignored. `repositories.yaml` and `repositories.lock` describe repository
sources and revisions, not package membership.

A package contains `INFO.yaml`, optional `ARG.yaml`, a `Containerfile` or
target-specific Containerfiles, and optional `overlay/`. Outputs are normally
deterministic `.tar.zst` archives; an output may declare `mode: raw` to publish
a single file byte-identically.

Dependency outputs are staged under `/deps/<package>/<artifact>/` in the build
context. Raw dependencies remain files.

## Development

Requirements: Go (see `go.mod`), Make, Podman, GNU tar with zstd support, zstd,
`sha256sum`, and for the end-to-end suite `uv` with Python 3.13. No Git CLI is
required: repository materialization uses pure-Go go-git.

```sh
go vet ./...
go test ./...
uv sync --locked
uv run --locked ruff check .
uv run --locked ruff format --check .
```

The end-to-end suite is a black-box pytest harness that drives a prebuilt
`klepkg` binary. Build one and point `KLEPKG_BIN` at it:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o dist/klepkg-test-linux-amd64 ./cmd/klepkg
KLEPKG_E2E=1 KLEPKG_BIN="$PWD/dist/klepkg-test-linux-amd64" uv run --locked pytest test/e2e -v
```

The fixture covers multiple targets, dependency chains, multiple artifacts, raw
passthrough, no-op rebuilds, target-specific rebuilds, and failed build cleanup.
The suite is skipped unless `KLEPKG_E2E=1` is set, and fails fast when `KLEPKG_BIN`
or a required host tool is missing.

## Release

Static binaries are built with `CGO_ENABLED=0`:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags '-s -w -X main.version=v0.1.0' -o dist/klepkg-v0.1.0-linux-amd64 ./cmd/klepkg
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags '-s -w -X main.version=v0.1.0' -o dist/klepkg-v0.1.0-linux-arm64 ./cmd/klepkg
(cd dist && sha256sum klepkg-* > SHA256SUMS)
```

Tagged `v*` releases publish raw per-architecture static binaries (plus optional
`SHA256SUMS`); there are no runtime archives. The bundle's `bootstrap.mk` pins
the version, release URL, and per-architecture SHA-256 values; the root Makefile
verifies the downloaded binary against those pins before installing it as
`./klepkg` and executing it directly on the host.

See `../DETAILS.md` for the design baseline and `TODO.md` for remaining work.
