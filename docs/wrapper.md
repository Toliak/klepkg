# Wrapper

The canonical bundle entry point is `wrapper/klepkgw`; each bundle carries a
checked-in copy and a shell-compatible `klepkgw.conf` with version, release
URL, and per-architecture SHA-256 pins. All fixed runtime state lives under the
ignored `.klepkg/` root.

The wrapper has one responsibility: lazily acquire and verify the pinned static
tool at `.klepkg/tool/klepkg`, then execute it with the original command and
arguments from the bundle root. Every command, including `build`, `dist`,
`clean`, and `plan`, uses this same pass-through path. Downloads are verified
against the per-architecture SHA-256 pins before execution; a matching cached
tool is reused without network access.

There are no bundle-specific wrapper actions, generated Makefiles, generated
shell helpers, or generated build files. No `klepkg` command installs or updates
the wrapper.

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
KLEPKG_FILE="$PWD/../klepkg/dist/klepkg" ./klepkgw init --update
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
  ./klepkgw init --update
```

The asset name is looked up directly beneath the base URL. Wrapper tests live
in `test/e2e/test_klepkgw.py`; see [development.md](development.md).
