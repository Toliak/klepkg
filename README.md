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
klepkg generate                 # validate and write generated Makefile + helper
klepkg schema [bundle|info]      # print an embedded JSON Schema to stdout
klepkg --version
```

`check` and `generate` share one loader and resolver. `generate` writes through
a temporary file and leaves the previous Makefile untouched on failure.

`bundle.yaml` and package `INFO.yaml` are validated against embedded draft
2020-12 JSON Schemas (`internal/schema/bundle.schema.json` and
`internal/schema/info.schema.json`), which are the structural source of truth
for unknown fields, required properties, name patterns, enums, target base
alternatives, output-type constraints, and local/git repository conditions.
The loader/resolver additionally enforces semantic rules that JSON Schema
cannot express, such as duplicate names, references between selected packages,
and path safety. `klepkg schema [bundle|info]` works outside a bundle and writes
the exact embedded schema to stdout, for example:

```sh
./klepkgw klepkg:schema info > info.schema.json
```

## Bundle files

- `bundle.yaml` — single declarative configuration: package references,
  reusable `build_environments` (`build_platform`, `family`, and either a pinned
  base image or a package-built image reference), `repositories`, and default
  target
- `bundle-config.yaml` — committed non-secret configuration values and wiring
  expressions keyed by bundle-local value name or `<local-package>/<ARG>`
- `repositories.lock` — resolved external repository revisions
- `klepkgw` — stable wrapper copy; canonical source at `wrapper/klepkgw`
- `klepkgw.conf` — shell-compatible tool version, release URL, and per-architecture hashes
- `.tool/klepkg` — ignored downloaded tool
- `packages/` — optional bundle-local packages

Package selections live under each repository in `bundle.yaml` and form the
exhaustive set of packages in the build plan. Build dependencies are not
selected automatically: every transitive dependency must also be listed.
Packages present in a repository but omitted from the bundle are ignored.
`repositories.lock` pins external repository revisions. A target is an
artifact platform such as `linux/amd64` or `linux/arm64`; targets are derived
from the explicit package Containerfile selectors and must be realizable by at
least one build environment. `default_target` must name a derived target. A
build environment's `base` references a selected package's sole image output and
names a `source_environment` with the same `build_platform` that builds it.
Repositories and package selections may set `environments: [...]` allowlists;
package lists replace repository defaults, and the base-image package must allow
its source environment.

Each selected package has a bundle-local name (defaulting to its source name)
and an optional `local_name`. Local names must be unique across the bundle.
Repository-level and package-level `rename_dependencies` rules map dependency
names written in `INFO.yaml` to final local package names; package rules
override repository rules. Package dependency entries contain package names
only, without repository qualification. A dependency may set
`allow_cross_environment: true` to permit resolution in another allowed build
environment when no same-environment variant exists.

A package contains `INFO.yaml`, optional `ARG.yaml`, explicitly selected
Containerfiles, and optional `overlay/`. `INFO.yaml` requires explicit
`containerfiles` entries; each entry pairs a file with a `family`, supported
`artifact_platforms`, and supported `build_platforms`. Compatibility and
Containerfile selection are derived from those entries; overlapping Cartesian
entries for the same `(family, artifact_platform, build_platform)` are errors.
`output_type` is `rootfs` (default) or `image`. Rootfs packages must end in an
artifact-only stage because builds use local Podman `--output`; they must declare
explicit single-file `outputs` (`mode: raw`, the default) produced by the
Containerfile. Output `path` and `filename` support reserved
`${KLEPKG_BUILD_*}` and `${KLEPKG_ARTIFACT_*}` placeholders expanded per node.
The tool publishes those files byte-identically and creates no archives on the
host; recipes that need archives create them inside the Containerfile. Image
packages declare or imply exactly one `mode: image` output and require the
target artifact platform to equal the selected build platform; the build saves
an OCI archive under `out/` for use as a package-built base image.

Recipes receive both `KLEPKG_BUILD_PLATFORM`/`KLEPKG_BUILD_OS`/`KLEPKG_BUILD_ARCH`
(and variant) and `KLEPKG_ARTIFACT_PLATFORM`/`KLEPKG_ARTIFACT_OS`/`KLEPKG_ARTIFACT_ARCH`
(and variant) as reserved build arguments. Native and cross builds share one
target per artifact platform. Each requested package and target selects the
unique allowed build environment matching the host platform; multiple host
matches require explicit `BUILD_ENVIRONMENT=<name>`, which must be allowed for
every requested package. Different packages may therefore build in different
environments in one invocation. Build paths are
`build/<target-slug>/<build-environment>/<local-package>/` and published paths
`out/<target-slug>/<build-environment>/<local-package>/`.

Dependency packages are passed as named Podman build contexts
`deps_<dependency-name>=out/<target-slug>/<build-environment>/<local-package>/`. The package Containerfile
consumes them with `COPY --from=deps_<dependency-name>` or `RUN --mount=...`;
artifacts are files at `<artifact>/<filename>`. The tool does not copy or
pre-extract dependency trees. Dependencies keep the same
artifact target and build platform and prefer the consumer's environment;
another allowed environment is used only when the dependency opts in with
`allow_cross_environment: true`.

## Configuration

Package arguments are declared in each package's `ARG.yaml` and are
package-scoped (`<local-package>/<ARG>`); the same ARG name in different
packages is independent. Definitions support `prompt`, `type` (`string`,
`secret`, `bool`, `path`, `enum`), `default`, `required`, `validate`, `enum`,
`choices`, and `allow_custom`:

```yaml
schema: 1
args:
  VERSION:
    type: string
    default: stable
    choices:
      - name: stable
        value: "1.2.3"
      - name: next
        value: "2.0.0-rc1"
    allow_custom: true
  URL:
    type: string
    default: "https://example.invalid/${VERSION}/artifact"
```

Choosing a choice name resolves to its `value`; custom strings are accepted
when `allow_custom` is true (the default). Enums remain strict literal lists.
Package defaults may reference other ARGs in the same package with `${NAME}`.

`bundle-config.yaml` is the single place for committed non-secret values,
overrides, wiring, and derived bundle-local values:

```yaml
schema: 1
values:
  RELEASE: "1.2.3"
  RELEASE_URL: "https://example.invalid/${RELEASE}/artifact"
  pinp/VERSION: "${RELEASE}"
  other/VERSION: "${RELEASE}"
```

Keys containing `/` are package-scoped variables; unqualified keys are
bundle-local values (never prompted and not auto-passed as build ARGs). In
bundle scope `${NAME}` refers to a bundle-local value and `${package/ARG}` to a
package variable. References resolve recursively with cycle detection, and
secret-tainted values may not leak into non-secret values, build-environment fields,
build ARGs, generated files, logs, or manifests. Explicit values in
`bundle-config.yaml` override package defaults. `bundle.yaml` build environments may also use `${...}` expansions.

`klepkg configure` loads package `ARG.yaml` definitions, prompts for package
variables not supplied by expressions, and writes non-secret overrides to
`bundle-config.yaml` atomically. It preserves bundle-local and `${...}` wiring
entries, but rewrites the file deterministically: hand-authored comments and
formatting in `bundle-config.yaml` are not preserved. Secret values are never
stored there; they live in the ignored `.bundle/config.secrets` (mode 0600).
Package arguments whose type is `secret` are rejected during `check`/`generate`
until a non-ARG secret mechanism exists, so secrets never become ordinary build
ARGs.

For non-interactive configuration, use `--defaults` or `--answers FILE` (keys
are scoped IDs such as `pinp/VERSION`). Environment variables named
`KLEPKG_<LOCAL>__<ARG>` (for example `KLEPKG_PINP__VERSION`) override values
when not already configured; `KLEPKG_<ARG>` is also accepted.

`klepkg generate` writes `generated/Makefile` and its deterministic sibling
`generated/klepkg-build.sh`. The Makefile contains the resolved graph, stamp
prerequisites, and per-node build invocations; the helper owns cleanup,
Podman invocation, output validation, file copying, manifest generation, and
atomic publication. No archiving is performed on the host. Both files execute without `klepkg`.

## Wrapper

The canonical bundle entry point is `wrapper/klepkgw`; each bundle carries a
checked-in copy and a shell-compatible `klepkgw.conf` with version, release
URL, and per-architecture SHA-256 pins. The wrapper lazily downloads the static
tool to `.tool/klepkg` for any `klepkg:*` command and dispatches `bundle:*`
actions separately. For remote URLs it verifies the asset against the
per-architecture SHA-256 pins before execution and caches a matching
`.tool/klepkg` without network access.

When `KLEPKG_BASE_URL` is supplied through the environment with a `file://`
scheme, the wrapper treats it as a trusted local development source: it
re-fetches and atomically replaces `.tool/klepkg` on every invocation and does
not check `KLEPKG_SHA256_*`. This lets a rebuilt local binary take effect
without updating hashes. A `file://` URL that comes only from `klepkgw.conf`
still requires normal SHA-256 verification, and committing a `file://` URL is
never intended. `file://` requires `curl`. No `klepkg` command installs or
updates the wrapper. Wrapper tests live in `test/e2e/test_klepkgw.py`.

## Development

Requirements: Go (see `go.mod`), a POSIX shell, coreutils, `sha256sum`, `curl`
or `wget`, Make, local Podman supporting `--build-context` and `--output`, and
for the end-to-end suite `uv` with Python 3.13. No host archive tools are
required; packages create archives inside their Containerfile.
No Git CLI is required: repository materialization uses pure-Go go-git v6 and
supports SHA-1 and SHA-256 repositories.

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
bundle checkout, build the asset named after the version and make it available
to the wrapper without updating pins (amd64 example):

```sh
make -C ../klepkg build VERSION=test1
cp ../klepkg/dist/klepkg ../klepkg/dist/klepkg-test1-linux-amd64
KLEPKG_VERSION=test1 \
KLEPKG_BASE_URL="file://$PWD/../klepkg/dist" \
  ./klepkgw klepkg:check
```

The end-to-end suite is a black-box pytest
harness that drives a prebuilt `klepkg` binary; `make e2e` builds
`dist/klepkg-test-linux-amd64`, sets `KLEPKG_E2E=1` and `KLEPKG_BIN`, and runs
the suite. The equivalent manual invocation is:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o dist/klepkg-test-linux-amd64 ./cmd/klepkg
KLEPKG_E2E=1 KLEPKG_BIN="$PWD/dist/klepkg-test-linux-amd64" uv --directory test run --locked pytest e2e -v
```

The fixture covers multiple artifact targets, a cross-compiled artifact target,
dependency chains, multiple artifacts, raw passthrough, bundle-local renaming
and dependency context aliases, explicit Containerfile selection, artifact-only
exports, a package-built base image, mixed build-environment selection,
cross-environment dependencies, all-packages/TARGET=all builds, no-op rebuilds,
target-specific rebuilds, and failed build cleanup.
Wrapper tests cover lazy tool acquisition, curl/wget selection, hash failures,
environment-supplied `file://` re-copying without checksum verification,
committed `file://` checksum enforcement, dispatch, and
`bundle:build`/`bundle:clean` without requiring Podman; the
real-binary wrapper smoke test follows the same `KLEPKG_E2E=1` gating. The
end-to-end fixture is skipped unless `KLEPKG_E2E=1` is set, and fails fast when
`KLEPKG_BIN` or a required host tool is missing.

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
downloads `.tool/klepkg`, verifies remote assets against those pins, and
executes the tool directly on the host.

See `../DETAILS.md` for the design baseline and `TODO.md` for remaining work.
