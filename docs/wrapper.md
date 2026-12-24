# Wrapper

The canonical bundle entry point is `wrapper/klepkgw`; each bundle carries a
checked-in copy and a shell-compatible `klepkgw.conf` with version, release
URL, and per-architecture SHA-256 pins. All fixed runtime state lives under the
ignored `.klepkg/` root. The wrapper lazily downloads the static tool to
`.klepkg/tool/klepkg` for any `klepkg:*` command and dispatches `bundle:*`
actions separately: `bundle:build` and `bundle:dist` run
`.klepkg/generated/Makefile`, and `bundle:clean` delegates removal of configured
build/out/dist roots to `.klepkg/generated/klepkg-build.sh` before removing
`.klepkg/generated/`. For
downloads it verifies the asset against the per-architecture SHA-256 pins
before execution and caches a matching `.klepkg/tool/klepkg` without network
access.

No `klepkg` command installs or updates the wrapper. `bundle:*` commands never
download or require `klepkg`.

## Bundle actions

`bundle:build` and `bundle:dist` require `.klepkg/generated/Makefile` and GNU
Make. `bundle:clean` requires only a POSIX shell and coreutils; when the
generated helper exists it removes the build, output, and dist directories
recorded at generation time, then the wrapper removes `.klepkg/generated/`
while preserving `.klepkg/tool/`, `.klepkg/secrets/`, and `.klepkg/repos/`. If
the helper is absent, the wrapper removes generated files only and warns that
configured build/out/dist directories could not be discovered.

## `klepkgw.conf`

Tool pins live in `klepkgw.conf`, a public shell-compatible wrapper
configuration file with environment-overridable defaults:

- `KLEPKG_VERSION` — the requested release, default `v0.1.0`;
- `KLEPKG_BASE_URL` — the release URL, derived from the version by default;
- `KLEPKG_SHA256_AMD64` and `KLEPKG_SHA256_ARM64` — required artifact hashes.

There is no bootstrap image. Release assets are raw per-architecture static
binaries:

- `klepkg-$(KLEPKG_VERSION)-linux-amd64`;
- `klepkg-$(KLEPKG_VERSION)-linux-arm64`;
- `SHA256SUMS` (optional).

`./klepkgw` verifies the downloaded asset against `klepkgw.conf` instead of
trusting a checksum downloaded from the same location. Unsupported host
architectures fail explicitly. `curl` is preferred; `wget` is used when `curl`
is unavailable.

## Local development binary

Set `KLEPKG_FILE` through the environment to a binary path. The wrapper treats
it as a trusted local source, copies it and atomically replaces `.klepkg/tool/klepkg`
on every invocation, and skips SHA-256 checks, architecture checks, and
downloader prerequisites, so a rebuilt binary takes effect without updating
hashes. A `KLEPKG_FILE` set only in `klepkgw.conf` is ignored. Missing or
non-regular files fail without installing or replacing the tool.

Until the configured release is published, build a binary in a `klepkg`
checkout and point `KLEPKG_FILE` at it:

```sh
make -C ../klepkg build
KLEPKG_FILE="$PWD/../klepkg/dist/klepkg" ./klepkgw klepkg:init --update
```

## Testing a pinned download

Alternatively, place the binary under an HTTP root as
`klepkg-$KLEPKG_VERSION-linux-$arch` (amd64 example), serve it, and use the
pinned workflow with overrides (downloads always verify SHA-256):

```sh
cp ../klepkg/dist/klepkg ../klepkg/dist/klepkg-test1-linux-amd64
KLEPKG_VERSION=test1 \
KLEPKG_BASE_URL=http://127.0.0.1:8000 \
KLEPKG_SHA256_AMD64=<sha256> \
  ./klepkgw klepkg:init --update
```

The asset name is looked up directly beneath the base URL. Wrapper tests live
in `test/e2e/test_klepkgw.py`; see [development.md](development.md).
