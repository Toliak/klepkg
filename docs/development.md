# Development

Requirements: Go (see `go.mod`), a POSIX shell, coreutils, `sha256sum`, `curl`
or `wget`, local Podman supporting `--build-context`, read-only bind mounts, and
`--output`, and for the end-to-end suite `uv` with Python 3.13. GNU Make is used
only by this repository's development Makefile; bundle builds execute directly
through `klepkg`. No host archive tools are
required; packages create archives inside their Containerfile. No Git CLI is
required: repository materialization uses pure-Go go-git v6 and supports SHA-1
and SHA-256 repositories.

The Python test environment is defined by `test/pyproject.toml` and
`test/uv.lock`; run `uv` from `test/` (or use `uv --directory test`).

The root `Makefile` provides the development workflow:

```sh
make build    # static host binary at dist/klepkg (VERSION defaults to dev)
make vet
make test
make lint     # uv sync --locked, Ruff check, Ruff format --check
make e2e      # build test binary and run the gated pytest suite
make check    # vet, test, and lint
make clean    # remove dist/ and coverage.out
```

`make build` accepts `VERSION=...`. For a quick local wrapper test from a
bundle checkout, build the binary and point `KLEPKG_FILE` at it without updating
pins:

```sh
make -C ../klepkg build
KLEPKG_FILE="$PWD/../klepkg/dist/klepkg" ./klepkgw check
```

The end-to-end suite is a black-box pytest harness that drives a prebuilt
`klepkg` binary; `make e2e` builds `dist/klepkg-test-linux-amd64`, sets
`KLEPKG_E2E=1` and `KLEPKG_BIN`, and runs the suite. The equivalent manual
invocation is:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o dist/klepkg-test-linux-amd64 ./cmd/klepkg
KLEPKG_E2E=1 KLEPKG_BIN="$PWD/dist/klepkg-test-linux-amd64" uv --directory test run --locked pytest e2e -v
```

The fixture uses non-default `bundle.yaml` build/out paths and covers multiple
artifact targets, a cross-compiled artifact target,
dependency chains, multiple artifacts, raw passthrough, bundle-local renaming
and dependency context aliases, explicit Containerfile selection, artifact-only
exports, package-built base images, composed child bundle imports with inherited
configuration and overrides, mixed build-environment selection, cross-environment
dependencies, secret bind-mount builds with cache-aware secret rotation, image
output secret warnings, all-packages and all-target builds, read-only planning
with optional SVG graph output, flat dist exports, no-op rebuilds,
target-specific rebuilds, and failed build cleanup. It also verifies that `generate` is gone and no generated build files
are produced.

Wrapper tests cover lazy tool acquisition, curl/wget selection, hash failures,
environment-supplied `KLEPKG_FILE` re-copying without checksum verification,
ignoring committed `KLEPKG_FILE`, and direct command/argument pass-through to
the tool; the real-binary wrapper smoke test follows the same `KLEPKG_E2E=1`
gating. The end-to-end fixture is skipped unless `KLEPKG_E2E=1`
is set, and fails fast when `KLEPKG_BIN` or a required host tool is missing.

## Release

Static binaries are built with `CGO_ENABLED=0`. Build both release
architectures and `SHA256SUMS` with:

```sh
make release VERSION=v0.1.0
```

This writes `dist/klepkg-v0.1.0-linux-amd64`,
`dist/klepkg-v0.1.0-linux-arm64`, and `dist/SHA256SUMS`.

Tagged `v*` releases publish raw per-architecture static binaries (plus optional
`SHA256SUMS`); there are no runtime archives. The canonical wrapper source is
`wrapper/klepkgw`; each bundle carries a copy and a `klepkgw.conf` pinning the
version, release URL, and per-architecture SHA-256 values. The wrapper lazily
downloads `.klepkg/tool/klepkg`, verifies downloads against those pins, and executes
the tool directly on the host.

See [design.md](design.md) for the design baseline and `../TODO.md` for
remaining work.
