# klepkg

`klepkg` is a container-native build and packaging tool. It validates a bundle,
resolves packages across build targets, and builds named artifacts with Podman.
Package recipes do not depend on a distribution's native packaging format.

The name comes from *kleptomania* — an irresistible urge to take things — but
with a packaging twist: when you see a tool, library, source tree, or data file,
klepkg gives you the undeniable urge to package it.

## Quick start

Run these on the host from a bundle root, or pass `--root <dir>`:

```sh
klepkg init [--update]          # materialize repositories, prompt for HTTPS credentials if needed, write lock
klepkg configure [--defaults]   # collect environment values
klepkg check                    # validate offline; no writes or Podman
klepkg plan [--package <name>] [--target <platform|all>] [--graph <file.svg>] [--accept-stale-cache <package>]  # inspect; optionally write SVG graph
klepkg build [--package <name>] [--target <platform|all>] [--build-environment <name>] [--jobs <n>] [--accept-stale-cache <package>]
klepkg dist [--target <platform|all>] [--build-environment <name>] [--jobs <n>] [--accept-stale-cache <package>]
klepkg clean
klepkg schema [bundle|info|arg|bundle-config]  # print an embedded JSON Schema to stdout
klepkg completion zsh           # print zsh completion code to stdout
klepkg --version
```

Every command accepts `--log-level <error|warn|info|debug>` before or after the
command; `KLEPKG_LOG_LEVEL` sets the default (`info` when unset). Levels gate
`klepkg` diagnostics on stderr; command output and Podman output are unchanged.

A bundle exposes the same workflow through `./klepkgw`, which passes every
command and argument directly to the tool. The wrapper lazily acquires the
pinned `klepkg` binary when needed; there are no bundle-specific wrapper
commands.

## Zsh completion

Install the generated completion function in a directory on your zsh `fpath`:

```sh
mkdir -p ~/.zsh/completions
klepkg completion zsh > ~/.zsh/completions/_klepkg
```

The completion covers `klepkg` and `./klepkgw`, including commands, options,
and bundle-specific package, target, and build-environment names. Wrapper
completion uses only an already-cached `.klepkg/tool/klepkg` for dynamic values
and never downloads the tool. Regenerate the file after upgrading `klepkg`.

## Documentation

Start with [Quick start](docs/quickstart.md); the remaining guides are
task-oriented and share one field reference:

- [Quick start](docs/quickstart.md) — build one package from an empty bundle
- [Bundle](docs/bundle.md) — `bundle.yaml`, selections, targets, paths, and child bundles
- [Packages](docs/packages.md) — `INFO.yaml`, rootfs and image outputs, Containerfile contract
- [Dependencies](docs/dependencies.md) — declaring and consuming build dependencies
- [Build environments and base images](docs/base-images.md) — external and package-built `BASE_IMAGE`, inheritance chains
- [Configuration](docs/configuration.md) — `ARG.yaml`, `bundle-config.yaml`, wiring, `configure`
- [Secrets](docs/secrets.md) — secret storage and read-only bind mounts
- [Distribution and OCI export](docs/distribution.md) — multi-target `dist` and `oci_export`
- [Reference](docs/reference.md) — field tables, reserved names, paths, commands
- [Workflow](docs/workflow.md) — prerequisites, lifecycle, locking, recovery
- [Wrapper](docs/wrapper.md) — `klepkgw`, `klepkgw.conf`, verified downloads, `KLEPKG_FILE`
- [Development](docs/development.md) — build, test, lint, end-to-end, and release workflow
- [Design baseline](docs/design.md) — architecture decisions, constraints, deferred features

## Development

Requirements: Go (see `go.mod`), a POSIX shell, coreutils, `sha256sum`, `curl`
or `wget`, local Podman supporting `--build-context` and `--output`, and for the
end-to-end suite `uv` with Python 3.13. GNU Make is only used by this
repository's own development Makefile, not by bundles or builds.

```sh
make build    # static host binary at dist/klepkg
make check    # vet, test, and lint
make e2e      # build test binary and run the gated pytest suite
```

See [Development](docs/development.md) for manual commands and release details.
See [design.md](docs/design.md) for the design baseline and
[TODO.md](TODO.md) for remaining work.
