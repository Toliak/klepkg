# Workflow

`klepkg` is driven from a bundle root through the checked-in `./klepkgw`
wrapper, or by invoking the `klepkg` binary directly (`--root <dir>` selects a
bundle root).

```sh
./klepkgw init [--update]
./klepkgw configure [--defaults | --answers <file>]
./klepkgw check
./klepkgw plan [--package <name>] [--target <platform|all>] [--build-environment <name>]
./klepkgw build [--package <name>] [--target <platform|all>] [--build-environment <name>] [--jobs <n>]
./klepkgw dist [--target <platform|all>] [--build-environment <name>] [--jobs <n>]
./klepkgw clean
```

`./klepkgw` passes every command and argument directly to `klepkg`; there are
no bundle-specific wrapper actions. The wrapper lazily acquires the pinned tool
for any command, and `clean` also requires the tool because it reads the
configured paths from `bundle.yaml`.

## Host prerequisites

Tool acquisition requires:

- a POSIX shell;
- coreutils;
- `sha256sum`;
- `curl` or `wget`.

Running `build` or `dist` additionally requires:

- local Podman with `--build-context`, read-only bind mounts, and `--output`;
- coreutils (including `sha256sum`).

GNU Make is not required. No host archive tools are required; packages that need
archives create them inside their Containerfile. The host does not need Git, a
YAML runtime, or a preinstalled `klepkg`. Repository materialization uses pure-Go
go-git v6 and supports SHA-1 and SHA-256 repositories.

## Lifecycle

1. `./klepkgw init` lazily acquires `.klepkg/tool/klepkg` if needed and runs
   `klepkg init`, which materializes the declared repositories and composed
   child bundles (recursively) under `.klepkg/repos/` and writes the recursive
   `repositories.lock`.
2. `./klepkgw configure` runs `klepkg configure` directly on the host. It reads
   package `ARG.yaml` definitions, updates non-secret values in
   `bundle-config.yaml`, and writes per-secret files under `.klepkg/secrets/`
   when secret values are provided. Initialization does not create
   configuration automatically.
3. `./klepkgw check` validates the composed bundle offline on the host with no
   Podman, writes, or validation-time network access. Nested bundles and
   repositories must already be initialized and locked.
4. `./klepkgw plan` resolves the same selected plan as `build`, validates
   environment selection, and prints the nodes, artifacts, dependencies, and
   intended Podman operations without writing or executing anything.
5. `./klepkgw build [--package <name>] [--target <platform|all>] [--build-environment <name>] [--jobs <n>]`
   resolves the current bundle and executes builds with local Podman.
   `--target` defaults to the explicit default artifact platform from
   `bundle.yaml`; `--target all` builds all derived artifact platforms. Omitting
   `--package` builds all compatible packages for the target. Each
   package/target selects the unique allowed host-native build environment from
   its repository/package allowlist; `--build-environment <name>` overrides it
   when allowed. Mixed environments can build in one invocation. `--jobs`
   defaults to the available CPU count. When `bundle.yaml` enables `oci_export`,
   selected image packages are loaded into local Podman storage and tagged
   `<prefix><name>:<version>` after their output succeeds; this export phase also
   runs on no-op rebuilds.
6. `./klepkgw dist [--target <platform|all>]` builds the selected target's nodes
   and atomically replaces `<paths.dist>/` with flat versioned artifacts named
   by each output's `export_filename`. `--target all` exports all targets;
   export names must be unique among nodes selected together.
7. `./klepkgw clean` reads the configured paths from `bundle.yaml` and removes
   `paths.build`, `paths.out`, and `paths.dist`, plus any legacy
   `.klepkg/generated/` directory. It preserves `.klepkg/tool/`,
   `.klepkg/secrets/`, `.klepkg/repos/`, and final images exported to local
   Podman storage.

`check`, `plan`, `build`, `dist`, and `clean` share the composed loader and
resolver. `check` and `plan` are read-only and Podman-free; `build` and `dist`
re-resolve the current bundle on every invocation, so there is no generated
build graph that can become stale. All tool commands are offline once the tool
is installed; only wrapper tool acquisition and `klepkg init` repository
materialization may use network access.

Any `./klepkgw` command may download the tool when `.klepkg/tool/klepkg` is
missing or does not match `klepkgw.conf`. Once installed and verified, later
commands reuse it without network access.

## Execution model

All `klepkg` commands run directly on the host; there is no bootstrap container,
generated Makefile, generated shell runner, or root Makefile. `./klepkgw` is a
thin POSIX-shell entry point that acquires the pinned tool and executes it.
`klepkg build` and `klepkg dist` schedule local Podman subprocesses directly,
compute build keys, maintain stamps, publish artifacts atomically, and clean up
failed attempts.

A user who distrusts host execution can run the entire workflow inside their
own development container. Builds still require Podman, so that container must
provide it; nested Podman is not part of the default design.

## Updating repositories

Repository revisions are locked in `repositories.lock`. A successful
`./klepkgw init` creates this file; commit it. Later runs honor the locked
commit and do not follow moved refs. Refresh the lock explicitly with:

```sh
./klepkgw init --update
```

`bundle.yaml` is not environment-overridable. `--update` refreshes the entire
recursive lock tree, while normal init honors all locked commits including
nested child bundles and repositories. For a fully offline development run of
`./klepkgw init`, point the `repositories` (or composed `bundles`)
section at a local git checkout with a `file://` URL (for example
`url: file:///absolute/path/to/kle-oss-packages`); go-git serves `file://`
repositories without a Git CLI. Keep such local-only changes out of commits.

If `bundle.yaml` selects packages or targets that are not present in the locked
commit, `check` fails with a missing package error. Run
`./klepkgw init --update` to advance the lock, or pin a commit that contains the
selected packages.

The committed repository configuration does not include `repositories.lock`
until initialization has succeeded. `check` and `plan` require the lock and
materialized repository, so run `init` first and commit the resulting
`repositories.lock`.

## Recovery and cleanup

- Re-download the tool: remove `.klepkg/tool/klepkg` and run any `./klepkgw`
  command, such as `./klepkgw init`.
- Re-materialize repositories: remove `.klepkg/repos/` and run
  `./klepkgw init`.
- Reset configuration answers: edit or remove `bundle-config.yaml` and
  `.klepkg/secrets/`, then run `./klepkgw configure`.
- Remove build outputs: `./klepkgw clean`.
- After changing package definitions, rerun `./klepkgw check`, inspect with
  `./klepkgw plan` if useful, and rerun `./klepkgw build`.
