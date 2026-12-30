# Workflow

`klepkg` runs from a bundle root through the checked-in `./klepkgw` wrapper, or
by invoking the `klepkg` binary directly (`--root <dir>` selects a bundle root).

```sh
./klepkgw init [--update]
./klepkgw configure [--defaults | --answers <file>]
./klepkgw check
./klepkgw plan [--package <name>] [--target <platform|all>] [--build-environment <name>] [--accept-stale-cache <package>]
./klepkgw build [--package <name>] [--target <platform|all>] [--build-environment <name>] [--jobs <n>] [--accept-stale-cache <package>]
./klepkgw dist [--target <platform|all>] [--build-environment <name>] [--jobs <n>] [--accept-stale-cache <package>]
./klepkgw clean
./klepkgw schema [bundle|info|arg|bundle-config]
./klepkgw completion zsh
```

`./klepkgw` passes every command and argument directly to `klepkg`; there are
no bundle-specific wrapper actions. The wrapper lazily acquires the pinned tool
for any command, and `clean` also requires the tool because it reads the
configured paths from `bundle.yaml`.

## Host prerequisites

Tool acquisition requires a POSIX shell, coreutils, `sha256sum`, and `curl` or
`wget`. Running `build` or `dist` additionally requires local Podman with
`--build-context`, read-only bind mounts, and `--output`, plus coreutils
(including `sha256sum`). GNU Make is not required. No host archive tools, Git,
YAML runtime, or preinstalled `klepkg` are required.

## Lifecycle

1. `./klepkgw init` lazily acquires `.klepkg/tool/klepkg` if needed and
   materializes declared repositories and composed child bundles (recursively)
   under `.klepkg/repos/`, writing the recursive `repositories.lock`. If an
   HTTPS repository requires authentication and no credential is stored, `init`
   prompts for token or username/password credentials, stores them under
   `.klepkg/secrets/_git/` after a successful fetch, and reuses them later.
2. `./klepkgw configure` reads package `ARG.yaml` definitions, writes
   non-secret overrides to `bundle-config.yaml`, and writes secret files under
   `.klepkg/secrets/`. See [configuration](configuration.md) and
   [secrets](secrets.md).
3. `./klepkgw check` validates the composed bundle offline, without Podman or
   writes. Nested bundles and repositories must already be initialized and
   locked.
4. `./klepkgw plan` performs the same validation and selection as `build` and
   prints nodes, artifacts, dependencies, and intended Podman operations
   without executing anything. It is read-only by default; `--graph <file.svg>`
   also writes the selected dependency and target-artifact graph as a
   self-contained SVG (SVG only, no PNG or host image tooling).
5. `./klepkgw build` resolves the current bundle directly and executes local
   Podman builds. `--target` defaults to `bundle.yaml`'s `default_target`;
   `--target all` builds every derived target. Omitting `--package` builds all
   compatible packages for the target. Each package/target selects the unique
   allowed host-native environment unless `--build-environment` overrides it.
   `--jobs` defaults to available CPUs. `--accept-stale-cache <package>` is
   repeatable and reuses an existing valid cached result for the named package
   even when its build key changed, preserving its old stamp key so dependents
   and package-built base-image consumers stay cached; it fails if the package
   is not selected or has no valid cached result for the changed key, and warns
   whenever a key mismatch is bypassed. The same flag is accepted by `plan`
   (which marks the requested nodes) and `dist`.
6. `./klepkgw dist` builds the selected targets, atomically replaces
   `paths.dist/` with flat versioned exports named by `export_filename`, and
   loads/tags selected image packages in local Podman storage when
   `oci_export` is enabled. See [distribution](distribution.md).
7. `./klepkgw clean` removes `paths.build`, `paths.out`, and `paths.dist` plus
   any legacy `.klepkg/generated/` directory. It preserves `.klepkg/tool/`,
   `.klepkg/secrets/`, `.klepkg/repos/`, and images exported to Podman storage.

All commands share the same loader and resolver. `check` and `plan` are
offline and Podman-free; `plan` is read-only unless `--graph` explicitly
requests its SVG output. `build` and `dist` re-resolve the bundle on every
invocation, so there are no generated build files to become stale. Only wrapper
tool acquisition and `klepkg init` repository materialization may use network
access; once installed, commands work offline.

## Execution model

All `klepkg` commands run directly on the host. `klepkg build` and
`klepkg dist` schedule local Podman subprocesses, compute build keys, maintain
stamps, publish artifacts atomically, and clean up failed attempts. There are no
generated Makefiles or shell build helpers. A user who distrusts host execution
can run the workflow inside their own container that provides Podman; nested
Podman is not part of the default design.

`klepkg build` builds and publishes structured artifacts without exporting OCI
images. `klepkg dist` additionally loads/tags selected image packages in local
Podman storage when `oci_export` is enabled.

## Repository lock

`repositories.lock` pins resolved external repository revisions. A successful
`init` creates it; commit it. Later runs honor locked commits and do not follow
moved refs. Refresh explicitly with:

```sh
./klepkgw init --update
```

`--update` refreshes the entire recursive lock tree; normal init honors all
locked commits including nested child bundles and repositories. For offline
development, point a repository or bundle `url` at a local checkout with a
`file://` URL; keep such local-only changes out of commits.

If `bundle.yaml` selects packages or targets missing from the locked commit,
`check` fails. Run `./klepkgw init --update` to advance the lock, or pin a commit
that contains the selection. Before the first successful initialization,
`repositories.lock` does not exist; commit it afterwards.

## Recovery and cleanup

- Re-download the tool: remove `.klepkg/tool/klepkg` and run any `./klepkgw`
  command.
- Re-materialize repositories: remove `.klepkg/repos/` and run `./klepkgw init`.
- Reset configuration: edit or remove `bundle-config.yaml` and package secret
  files under `.klepkg/secrets/` (preserve `_git/` to keep git credentials),
  then run `./klepkgw configure`.
- Reset a git credential: remove its `.klepkg/secrets/_git/<hash>/` directory and
  run `./klepkgw init`; the next fetch prompts again.
- Remove build outputs: `./klepkgw clean`.
- After changing package definitions, rerun `check` (and optionally `plan`) then
  `build`.
