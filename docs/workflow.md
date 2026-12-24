# Workflow

`klepkg` is driven from a bundle root through the checked-in `./klepkgw`
wrapper, or by invoking the `klepkg` binary directly (`--root <dir>` selects a
bundle root).

```sh
./klepkgw klepkg:init [--update]
./klepkgw klepkg:configure [--defaults | --answers <file>]
./klepkgw klepkg:check
./klepkgw klepkg:generate
./klepkgw bundle:build [PACKAGE=<name>] [TARGET=<platform>] [BUILD_ENVIRONMENT=<name>]
./klepkgw bundle:dist [TARGET=<platform>]
./klepkgw bundle:clean
```

`klepkg:*` commands are generic pass-throughs to the tool CLI. `bundle:*`
commands never acquire or require `klepkg`.

## Host prerequisites

Tool acquisition and validation require:

- a POSIX shell;
- coreutils;
- `sha256sum`;
- `curl` or `wget`.

Running `bundle:build` additionally requires:

- GNU Make;
- local Podman with `--build-context`, read-only bind mounts, and `--output`;
- coreutils (including `sha256sum`).

No host archive tools are required; packages that need archives create them
inside their Containerfile. The host does not need Git, a YAML runtime, or a
preinstalled `klepkg`. Repository materialization uses pure-Go go-git v6 and
supports SHA-1 and SHA-256 repositories.

## Lifecycle

1. `./klepkgw klepkg:init` lazily acquires `.klepkg/tool/klepkg` if needed and runs
   `klepkg init`, which materializes the declared repositories and composed
   child bundles (recursively) under `.klepkg/repos/` and writes the recursive
   `repositories.lock`.
2. `./klepkgw klepkg:configure` runs `klepkg configure` directly on the host. It
   reads package `ARG.yaml` definitions, updates non-secret values in
   `bundle-config.yaml`, and writes per-secret files under `.klepkg/secrets/`
   when secret values are provided. Initialization does not create
   configuration automatically.
3. `./klepkgw klepkg:check` validates the composed bundle offline on the host
   with no Podman, writes, or validation-time network access. Nested bundles and
   repositories must already be initialized and locked.
4. `./klepkgw klepkg:generate` runs the same validation and writes
   `.klepkg/generated/Makefile` and `.klepkg/generated/klepkg-build.sh`
   atomically. A failed
   generation leaves the previous Makefile untouched.
5. `./klepkgw bundle:build [PACKAGE=<name>] [TARGET=<platform>] [BUILD_ENVIRONMENT=<name>]`
   invokes the generated Makefile and its helper, which use local Podman.
   `TARGET` defaults to the explicit default artifact platform from
   `bundle.yaml`; `TARGET=all` builds all derived artifact platforms. Omitting
   `PACKAGE` builds all compatible packages for `TARGET`. Each package/target
   selects the unique allowed host-native build environment from its
   repository/package allowlist; `BUILD_ENVIRONMENT=<name>` overrides it when
   allowed. Mixed environments can build in one invocation. When
   `bundle.yaml` enables `oci_export`, selected image packages are loaded into
   local Podman storage and tagged `<prefix><name>:<version>` after their stamp
   succeeds; this also runs on no-op rebuilds.
6. `./klepkgw bundle:dist [TARGET=<platform>]` invokes the generated Makefile
   `dist` target, which builds the selected target's nodes and atomically
   replaces `<paths.dist>/` with flat versioned artifacts named by each
   output's `export_filename`. `TARGET=all` exports all targets; export names
   must be unique among nodes selected together.
7. `./klepkgw bundle:clean` invokes the generated helper to remove the
   configured `paths.build`, `paths.out`, and `paths.dist` directories, then
   removes `.klepkg/generated/`. It preserves `.klepkg/tool/`,
   `.klepkg/secrets/`, `.klepkg/repos/`, and final images exported to local
   Podman storage. Without the generated helper it
   removes only generated files and reports that configured build/out/dist
   directories could not be discovered.

`check` and `generate` share one composed loader and resolver. `check` is
read-only; `generate` validates and renders the same resolved plan. Both are
offline and Podman-free once the tool is installed; child bundles and nested
repositories come from the initialized workspace and recursive lock.

Any `klepkg:*` command may download the tool when `.klepkg/tool/klepkg` is missing or
does not match `klepkgw.conf`. Once installed and verified, later `klepkg:`
commands reuse it without network access. Only wrapper tool acquisition and
`klepkg init` repository materialization may use network access.

## Execution model

All `klepkg` commands run directly on the host; there is no bootstrap container,
runner script, or root Makefile. `./klepkgw` is a thin POSIX-shell entry point
that dispatches `klepkg:*` pass-through commands or `bundle:*` actions.
`bundle:build` delegates to `.klepkg/generated/Makefile` and its generated
`klepkg-build.sh` helper, which invoke local Podman for each build node.

A user who distrusts host execution can run the entire workflow inside their
own development container. Builds still require Podman, so that container must
provide it; nested Podman is not part of the default design.

## Updating repositories

Repository revisions are locked in `repositories.lock`. A successful
`./klepkgw klepkg:init` creates this file; commit it. Later runs honor the locked
commit and do not follow moved refs. Refresh the lock explicitly with:

```sh
./klepkgw klepkg:init --update
```

`bundle.yaml` is not environment-overridable. `--update` refreshes the entire
recursive lock tree, while normal init honors all locked commits including
nested child bundles and repositories. For a fully offline development run of
`./klepkgw klepkg:init`, point the `repositories` (or composed `bundles`)
section at a local git checkout with a `file://` URL (for example
`url: file:///absolute/path/to/kle-oss-packages`); go-git serves `file://`
repositories without a Git CLI. Keep such local-only changes out of commits.

If `bundle.yaml` selects packages or targets that are not present in the locked
commit, `check` fails with a missing package error. Run
`./klepkgw klepkg:init --update` to advance the lock, or pin a commit that
contains the selected packages.

The committed repository configuration does not include `repositories.lock`
until initialization has succeeded. `check` and `generate` require the lock and
materialized repository, so run `init` first and commit the resulting
`repositories.lock`.

## Recovery and cleanup

- Re-download the tool: remove `.klepkg/tool/klepkg` and run any `./klepkgw klepkg:*`
  command, such as `./klepkgw klepkg:init`.
- Re-materialize repositories: remove `.klepkg/repos/` and run
  `./klepkgw klepkg:init`.
- Reset configuration answers: edit or remove `bundle-config.yaml` and
  `.klepkg/secrets/`, then run `./klepkgw klepkg:configure`.
- Remove build outputs: `./klepkgw bundle:clean`.
- After changing package definitions, rerun `./klepkgw klepkg:check`,
  `./klepkgw klepkg:generate`, and the relevant `./klepkgw bundle:build`.
