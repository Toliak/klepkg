# Packaging system — design details

Status: **design baseline**. This document records the design direction; the initial implementation is summarized in §17.

## 1. Purpose

The project is a container-native system for building and packing arbitrary artifacts:

- applications and command-line tools;
- libraries, headers, and other development files;
- source archives;
- data directories;
- any other file or directory tree a package wants to publish.

Podman is the container engine. Package definitions are independent of Arch's PKGBUILD and Debian's packaging format.

The system has two distinct goals:

1. Run builds in multiple Linux distribution environments.
2. Produce named artifacts — byte-identical files produced by the package recipe, plus associated metadata; packages that need an archive create it inside their Containerfile.

Building in several distributions does **not** imply that the resulting binaries are portable across those distributions. Runtime portability remains the package's responsibility and may require static linking, bundled libraries, or target-specific runtime dependencies.

## 2. Initial non-goals

The first version is not intended to:

- replace `apt`, `pacman`, or another system package manager;
- resolve runtime dependencies on a user's machine;
- guarantee cross-distribution binary compatibility;
- provide a remote build service or distributed build cache;
- solve every source-fetching, patching, or bootstrapping problem;
- define a universal build/development-file convention such as a sysroot for all packages.

These may be added later where useful, but they are not required for the basic model.

## 3. Main components and terminology

### Tool

The maintaining tool is stored separately from package definitions. Its primary responsibilities are to:

- initialize and validate repositories and bundles;
- read target, package, and ARG definitions;
- resolve the build graph;
- perform integrity checks;
- inspect and execute builds with local Podman;
- optionally produce lock and inspection metadata.

The tool owns build execution. It resolves the current bundle on each invocation, computes build keys, schedules nodes, invokes Podman, and publishes outputs; there are no generated executable build files.

### Package

A package is a build definition. It describes how to build something, not necessarily a single output file.

One package build may produce several named artifacts. For example, one C/C++-oriented package could produce `app`, `app-src`, `libapp`, and `app-dev`.

### Artifact

An artifact is one declared output of a package build. Its source inside the container is a single file produced by the recipe. The tool publishes it byte-identically, without repacking on the host. A package that needs an archive (for example a `.tar.zst` of a rootfs) creates that archive inside its Containerfile. Every artifact is handed to dependents as a file, not as an extracted tree.

Artifact names are scoped by their package. All artifacts from one build share its package revision, target, ARG values, and resolved dependencies.

### Target

A target is an artifact platform in canonical `os/arch[/variant]` form, such as `linux/amd64`, `linux/arm64`, or `darwin/arm64`. There is one target per artifact platform.

The execution platform is separate: a build environment supplies a `build_platform`, `family`, and base image. A target may be produced natively or cross-compiled under any build environment whose package Containerfile selectors support that artifact platform.

### Bundle

A bundle is a product- or project-specific collection of package references, target configuration, and bootstrap pins. Package definitions may live in bundle-local directories or in external Git repositories materialized under an ignored workspace directory; Git submodules are not used. The bundle's package list is the exhaustive selected build set: transitive build dependencies must also be selected, and unselected packages in a repository are ignored.

A bundle may compose child bundles (`bundles:` in `bundle.yaml`) by explicitly importing named child packages and build environments under parent-local names. Composition is flattened into the top-level plan: the top-level bundle owns configuration, locking, planning, and builds; child wrappers, default targets, child lock files, legacy generated files, and secrets are ignored.

### Build node

A build node variant is one package built for one target and one build environment. It is the unit of dependency ordering and incremental rebuilds and produces all of that package's declared artifacts for that target.

## 4. Repository and bundle layout

The exact repository layout is still flexible, but the conceptual layout is:

```text
tool/
└── ...                         # maintaining tool

packages/
└── <package>/
    ├── Containerfile            # explicitly selected build instructions
    ├── amd64-on-amd64.Containerfile  # optional variant-specific instructions
    ├── overlay/                # optional additional build context
    ├── INFO.yaml              # package metadata, outputs, dependencies, builds
    └── ARG.yaml               # build ARG declarations for the tool

package-bundle/
├── bundle.yaml                # declarative bundle configuration:
│                              # selection, build environments, repositories, paths
├── bundle-config.yaml         # non-secret values, overrides, and wiring
├── repositories.lock          # resolved repository revisions
├── klepkgw.conf              # shell-compatible tool version/URL/hash pins
├── klepkgw                    # stable handwritten host entry point
├── .klepkg/                   # ignored fixed state root
│   ├── tool/klepkg            # downloaded tool
│   ├── secrets/               # per-secret files <package>/<ARG> and _git/<url-hash>/
│   └── repos/                 # materialized repositories
├── packages/                  # optional bundle-local packages
├── bundles/                   # optional bundle-local child bundles
├── <paths.build>/             # temporary/intermediate build state; default build
├── <paths.out>/               # published artifacts and manifests; default out
└── <paths.dist>/              # flat exported artifacts; default dist
```

The bundle pins the tool version, release URL, and per-architecture hashes in `klepkgw.conf`. There is no bootstrap image, root Makefile, or generated build graph; `./klepkgw` lazily downloads the static tool binary to `.klepkg/tool/klepkg` and executes it directly on the host with all arguments passed through. There are no bundle-specific wrapper actions.

The optional top-level `paths.build`, `paths.out`, and `paths.dist` fields in `bundle.yaml` select bundle-relative directories for node working state, structured published artifacts, and flat export; they default to `build`, `out`, and `dist`. Child bundle `paths` are ignored. `klepkg clean` reads these paths from `bundle.yaml`, removes the three configured roots plus any legacy `.klepkg/generated/` directory, and preserves the tool, secret store, and materialized repositories.

## 5. Targets and build environments

A target is an artifact platform, and its canonical platform string is its identity. The `targets` map is absent from `bundle.yaml`; available targets are derived from the union of artifact platforms in explicit package `containerfiles` entries that at least one build environment can satisfy. `default_target` must name a derived target.

Build environments are reusable execution-side definitions:

```yaml
build_environments:
  debian-amd64:
    build_platform: linux/amd64
    family: debian
    base_image: docker.io/library/debian@sha256:<amd64-digest>

  debian-arm64:
    build_platform: linux/arm64
    family: debian
    base_image: docker.io/library/debian@sha256:<arm64-digest>

  somethingos:
    build_platform: linux/amd64
    family: debian
    base:
      package: somethingos-base
      source_environment: debian-seed
```

Each environment has one of `base_image` or `base`. `base` references the sole image output of a selected bundle-local package built under its named `source_environment`, which must have the same `build_platform`. Environment `family` identifies recipe compatibility; the base image is the build/recipe environment image, and the resulting environment may advertise a different family for recipes built inside it. Image-output packages require their artifact platform to equal the selected build platform, so the same image is also a valid artifact-platform base.

Repository and package selections may declare `environments: [...]`, an unordered allowlist of bundle-local build environment names. A package-level list replaces the repository default; an absent package list inherits the repository list; absence at both levels permits any compatible environment. Unknown names are errors, and a package with no compatible allowed environment is an error. A package used as a `base` image must allow its `source_environment`.

Package selections may set `exported: false` (default `true`) to keep a package out of `klepkg dist` flat and OCI export, such as an internal helper package. The package still builds when explicitly requested or when required as a dependency or base image by an exported package; its structured outputs remain available under `<paths.out>/`. Imported packages inherit the child package's `exported` setting and may override it in the parent bundle import entry.

`build_platform` and `artifact_platform` are deliberately separate. A target `linux/arm64` or `darwin/arm64` can be built in a `linux/amd64` build environment by cross-compiling. The local host is not configured: it determines which build environments run natively. The build execution engine resolves an environment per requested package and artifact target from that package's allowlist: it selects the unique allowed environment matching the host platform. Multiple allowed host-matching environments require explicit `--build-environment <name>`, and no host-matching allowed environment is an error. The explicit environment must be allowed for every requested package. Mixed environments can be built in one invocation: independent packages select their own environments, while dependencies use the resolved dependency nodes described below.

The build executor passes `KLEPKG_BUILD_PLATFORM`, `KLEPKG_ARTIFACT_PLATFORM`, and their parsed OS, architecture, and variant values as reserved build arguments. `BASE_IMAGE` is the selected environment's builder base image. Podman is invoked with the selected `build_platform`; stages execute on that platform and recipes derive output compilation from `KLEPKG_ARTIFACT_*`. Package ARGs may not use the reserved `KLEPKG_` prefix.

A Containerfile can use the supplied base image:

```Containerfile
ARG BASE_IMAGE=docker.io/library/debian:latest
FROM ${BASE_IMAGE}
```

The default value is a convenience for manual builds. The tool supplies the environment's authoritative value with `--build-arg BASE_IMAGE=...`.

### Explicit Containerfile selection

A package must explicitly list its `containerfiles`. Each entry names a package-relative `file`, a build `family`, and non-empty `artifact_platforms` and `build_platforms` lists. The entry covers the Cartesian product of those platform lists. Collisions are errors on the full tuple `(family, artifact_platform, build_platform)`, including collisions produced by overlapping lists; different artifact platforms may use different files with the same build platform. There is no common `containerfile` fallback and no root-level `families` or `platforms` compatibility allowlist. Package compatibility is the union of declared selector entries.

### Target- and variant-scoped dependency resolution

Build dependencies resolve within the same artifact target and build platform. Resolution prefers the consumer's exact build environment variant:

```text
app@linux/arm64@debian-amd64 -> libfoo@linux/arm64@debian-amd64
app@linux/amd64@debian-amd64 -> libfoo@linux/amd64@debian-amd64
```

A package dependency in `INFO.yaml` may set `allow_cross_environment: true` (default false). If allowed and no dependency node exists in the consumer's environment, resolution may select the unique allowed, compatible dependency node with the same artifact target and build platform but another environment. No candidate or multiple candidates are errors. Without the opt-in, a missing same-environment dependency is an error; image outputs remain forbidden as ordinary build dependencies.

## 6. Package definition

### `Containerfile`

Contains the build instructions. It may produce any directory layout the package needs. The tool does not require C/C++-specific installation layouts.

### `overlay/`

Contains additional files copied into the build context, such as patches, helper scripts, configuration, or source files.

### `INFO.yaml`

Describes at least:

- package name;
- package version (literal or a same-package `${ARG}` reference) and optional literal revision;
- output type (`rootfs` by default or `image`);
- explicit `containerfiles` selectors declaring the file, family, artifact platforms, and build platforms;
- explicit `outputs` for rootfs packages; image packages may omit `outputs` to use one implicit output named after the package;
- build dependencies, each optionally allowing cross-environment resolution.

An illustrative multi-output declaration is:

```yaml
name: app
version: 1.0.0

outputs:
  app:
    path: /out/app
  app-src:
    path: /out/app-src
  libapp:
    path: /out/libapp
  app-dev:
    path: /out/libapp-dev
```

Each rootfs output path must identify a single file produced by the Containerfile; output `path` and `filename` support reserved `${KLEPKG_BUILD_*}` and `${KLEPKG_ARTIFACT_*}` placeholders expanded per build node. `filename` is the stable structured-output and dependency-context name; optional `export_filename` controls only flat export names and may also use `${KLEPKG_PACKAGE_VERSION}`. If any declared output is missing or is not a regular file, the package build fails and none of its outputs are published as a successful build. Rootfs packages must declare explicit outputs; only image packages may omit `outputs` to get one implicit OCI image archive.

An output type of `rootfs` (the default) uses the artifact-only export contract: every declared output is a file created by the Containerfile and is published byte-identically. The tool performs no host archiving; recipes that need archives create them inside the Containerfile. This is the mode used for raw file outputs (§16, item 11).

An output type of `image` declares or implies exactly one `mode: image` output with no path or filename; explicit image outputs require a literal `name`, while an implicit output defaults its name to the package name. Its final Containerfile stage is the image rootfs rather than an artifact-only stage; the build is tagged temporarily, saved as an OCI image archive under `<paths.out>/`, hashed in the manifest, and consumed only as a base image (§16, item 16). Its artifact platform must equal the selected build platform. An image output may set `export_filename` for flat export; the archive's embedded internal tag is unchanged.

Image outputs declare a literal `name`; with bundle-level `oci_export.enabled` and `prefix`, `klepkg dist` also loads each selected image archive into local Podman storage and tags it `<prefix><name>:<version>` with literal concatenation, no injected `/`, no `latest`, and no platform suffix. `prefix` is required when enabled; combined references and tags are validated and collisions among co-selectable nodes are rejected. This distribution phase runs on no-op dist rebuilds using the published archive, preserves the previous distribution and package stamps if only export fails, and is not performed by `klepkg build`.

Dependencies may select only the artifacts they need:

```yaml
build_dependencies:
  - package: app
    outputs: [libapp, app-dev]
    version: ">= 1.0"
    allow_cross_environment: true
```

The version constraint is illustrative; `allow_cross_environment` is optional and defaults to false. Recipe-level dependencies should remain readable; any exact resolved revision or artifact identity belongs in resolved build metadata rather than being forced into every recipe.

### `ARG.yaml`

Describes build ARGs understood by the tool, including expected names, defaults, and validation. `BASE_IMAGE`, `KLEPKG_BUILD_*`, and `KLEPKG_ARTIFACT_*` are reserved tool-provided values and may not be declared by packages.

Secret values must never be passed as ordinary build ARGs. Package arguments declared with `type: secret` are provided to builds through a read-only bind mount from the dedicated `klepkg_secrets` build context:

```dockerfile
RUN --mount=type=bind,from=klepkg_secrets,source=TOKEN,target=/run/secrets/TOKEN,ro \
    tool --token-file /run/secrets/TOKEN ...
```

The mount id is the package-local ARG name, so packages remain independent of bundle-local names. Secret files live in ignored `.klepkg/secrets/<local-package>/<ARG>` and are never copied into compiled-in or generated build files. Buildah includes bind-mount source checksums in `RUN` history/cache keys, so changing a secret invalidates only the secret-using `RUN` and its downstream layers while earlier layers remain cached.

Image-output packages that declare secrets emit an unconditional warning during `check`/`plan` and when built, because the tool cannot determine whether a multi-stage recipe copies secret material into the published image rootfs. Secret checksums in local cache metadata are acceptable; the warning is not suppressed by omitting image history.

## 7. Artifact handoff between builds

There is no mandatory sysroot abstraction. A package's published artifact files are its build-time interface.

Dependency packages are exposed through named Podman build contexts. For a dependency reference name `lib`, the build passes:

```text
--build-context deps_lib=out/<target-slug>/<build-environment>/<local-package-name>/
```

The package Containerfile consumes it with `COPY --from=deps_lib ...` or `RUN --mount=from=deps_lib ...`. Artifacts are delivered as published files at `<artifact>/<filename>`. The tool does not copy or pre-extract dependency trees into a merged host context or into the package's main build context. A recipe that needs the contents of an archive unpacks it explicitly, subject to the package's own tooling.

Bundle-side rename rules make the context alias independent of the resolved local package name: a package keeps referring to the dependency name written in its `INFO.yaml`, while the bundle chooses which local package owns that name.

Secret-typed package arguments are staged by the build executor into a per-node `klepkg_secrets` named build context. Recipes consume them with `RUN --mount=type=bind,from=klepkg_secrets,source=<ARG>,target=/run/secrets/<ARG>,ro` and never as `--build-arg` values. Optional unset secrets appear as empty files in the staged context; required missing secrets fail the build.

A package-built target base image is not passed as a `deps_*` build context. Its OCI archive is published by the source node, and consuming nodes load it before invoking Podman and receive `BASE_IMAGE` as the matching local reference; the source node stamp is an implicit prerequisite. Image outputs cannot be selected as ordinary build-dependency artifacts.

This works equally for:

- headers and libraries;
- pkg-config or CMake metadata;
- source trees;
- data files;
- arbitrary package-specific content.

A package may choose to separate runtime and development outputs, but the tool does not require it to do so.

## 8. Build graph and execution

The tool expands packages across derived targets and matching build environments and resolves dependencies into a directed acyclic graph. Each node is a `package × target × build environment` variant. Dependencies keep the same artifact target and build platform, preferring the consumer environment and otherwise using an opted-in cross-environment node. Nodes for independent targets and environments remain parallelizable.

`klepkg build` and `klepkg dist` resolve the current bundle and execute this graph directly with a bounded worker pool. `--jobs` limits concurrent nodes and defaults to the available CPU count. `klepkg plan` renders the same selected graph and intended operations for inspection without executing anything. It is read-only by default; `--graph <file.svg>` additionally writes that selected graph as a self-contained SVG to one atomically replaced file and creates no build state. The output path is resolved from the invocation directory, its parent must already exist, and no directories are created. The graph shows selected nodes, target artifact roots, artifact dependency edges, package-built base-image edges, and cross-environment edges. Only SVG is supported; PNG rasterization and host image tools are not required. There is no generated Makefile, generated shell scheduler, or alternate executor; `klepkg check` and `klepkg plan` remain offline and Podman-free.

`--accept-stale-cache <local-package>` is a repeatable explicit opt-out from normal invalidation on `plan`, `build`, and `dist`. The named package must be present in the selected node closure.

Each build node has a stamp representing a validated, successful result. The stamp records a build key derived from the node's complete declared inputs and the hashes of all published files, including `manifest.json`. All declared artifacts are outputs of that node; artifact-level dependencies must not accidentally turn into independent rebuilds of the same package.

## 9. Build execution contract

The executor schedules each selected node after its dependencies complete. Each build node performs these steps:

1. Compute its build key from package metadata, the selected Containerfile, overlay, resolved arguments, secret content hashes, platforms and environment, dependency identities, and the source build key for a package-built image base.
2. If the stamp has the same key and every recorded published file still exists with its recorded hash, return successfully without invoking Podman or modifying the stamp.
3. If the node is named by `--accept-stale-cache` and its stamp key differs but every recorded published file still exists with its recorded hash, return successfully without invoking Podman or modifying the stamp, and warn that changed inputs were ignored. If its key differs and no valid cached result exists, fail before invoking Podman.
4. Otherwise remove the old stamp, create a clean temporary build/export directory, and build.
5. Use the package's `overlay/` directly as the main Podman build context (or an empty directory when there is no overlay).
6. Pass each declared dependency package output directory as a named build context (`deps_<dependency-name>`); do not copy or extract it.
7. Select the explicit Containerfile for `(family, artifact_platform, build_platform)` and pass it with `-f`.
8. For `rootfs` packages, invoke local `podman build` with the selected environment's base image and build platform, resolved non-secret ARGs (including reserved target/build platform values), named contexts, and `--output type=local,dest=...`; the Containerfile's final stage must be artifact-only.
9. For `image` packages, build with a deterministic temporary tag, save an OCI archive into the staging area, and remove the temporary tag; the final stage is the image rootfs.
10. Validate that every declared output exists in the exported root or image archive.
11. Validate that each declared rootfs output is a regular file and copy it byte-identically to its published path, or publish the image archive. The tool performs no archiving on the host.
12. Calculate artifact hashes, write a build manifest, and atomically publish the complete output set.
13. Write a new stamp with the build key and published-file hashes only after publication succeeds.

Temporary directories and atomic publication prevent a failed build from looking successful. A failed build must not leave a valid-looking stamp or partially published output set. Build filesystem layout, cleanup, manifest emission, Podman invocation, output-copy mechanics, and scheduling live in the Go build executor.

When a node declares secret arguments, the executor stages a temporary `klepkg_secrets` context (mode `0700`, files `0600`) and passes it with `--build-context`. It does not use `--no-cache`; cache correctness comes from Podman's bind-mount source checksums. Missing required secrets fail before Podman runs. Image-output nodes with secrets print an unconditional warning to stderr on every actual build.

### Incremental rebuilds

A node rebuilds when its build key changes or a recorded published file is missing or damaged. The key covers:

- package definition or overlay contents;
- selected Containerfile contents;
- target platform, build environment configuration, and validated base image reference;
- resolved non-secret ARG values and secret file hashes (never secret values);
- selected rootfs dependency artifacts and context contents;
- the source node's build key for a package-built image base;
- tool behavior that affects the build-key or build contract.

File modification times, generated-file timestamps (including timestamps in legacy build files), OCI archive bytes including creation metadata, and Podman version do not affect the key. Touching a recipe without changing it therefore does not rebuild. Changing a rootfs dependency's recipe without changing its selected artifact bytes does not invalidate consumers. Changing a package-built image base's inputs invalidates image consumers even when the rebuilt image happens to have identical content. The OCI archive digest is recorded for integrity and loading but is not used as dependency identity.

Only inputs declared by the package can be tracked. Recipes that consume mutable external data must pin it by digest or opt out of reuse. Reuse state consists of the stamps and published outputs; `clean` removes all of it. Independent nodes and independent target branches remain parallelizable.

`--accept-stale-cache <local-package>` (repeatable on `plan`, `build`, and `dist`) explicitly accepts an existing valid cached result for the named package even when its build key changed. The node is skipped without rewriting its stamp, output, or manifest, so its old stamp key remains the dependency/base identity and unchanged dependents stay cached. A requested package absent from the selected closure, or a requested node whose changed key has a missing or damaged cached result, is an error rather than a rebuild. `plan` records the requested stale-cache nodes; execution warns whenever a key mismatch is bypassed.

## 10. Integrity and build metadata

A build manifest should record, where available:

- package name, version, and revision;
- artifact target and build environment/platform;
- selected Containerfile;
- resolved base image, preferably by digest;
- resolved ARG values, excluding secrets;
- dependency identities and artifact hashes;
- output artifact names and hashes;
- tool identity/version.

Podman's version may be recorded for diagnostics, but it is not a required pin.

The tool does not normalize archive metadata; packages that publish archives are responsible for archive creation and reproducibility inside their Containerfile. Base images and other external inputs should be pinned when reproducibility matters.

## 11. Bundle responsibilities

A bundle may explicitly import packages and environments from child bundles at local paths inside its root or from pinned Git repositories. Imports are exhaustive and remapped into the parent namespace; missing imported dependencies, unresolved base references, duplicate imports, and composition cycles are errors. Child non-secret configuration values relevant to imported entities are inherited as namespaced defaults and overridden by the parent's configuration. Recursive `init` materializes and locks all nested resources in the top-level lock; `check`, `plan`, `build`, and `dist` load the composition offline and require it to be initialized.

The bundle determines:

- which packages participate (an exhaustive selection, including transitive build dependencies);
- bundle-local package names and dependency rename rules, including repository-wide defaults and package-specific overrides;
- which targets are enabled;
- package revisions or source locations;
- bundle-relative build and output paths (`paths.build`, `paths.out`);
- tool acquisition pins (`klepkgw.conf`);
- bundle-specific configuration and ARG overrides.

A generated lock file may capture exact resolved inputs for verification and reproducible rebuilds. It should complement, not unnecessarily complicate, human-written package recipes.

The structural rules for `bundle.yaml`, package `INFO.yaml` and `ARG.yaml`, and `bundle-config.yaml` live in embedded draft 2020-12 JSON Schemas, used both for runtime validation by `klepkg check`/`plan`/`configure` and for editor tooling via `klepkg schema [bundle|info|arg|bundle-config]`. Secret values are stored as raw files in the ignored `.klepkg/secrets/` store rather than in the YAML configuration schema. Schema-expressible constraints (unknown fields, required properties, name patterns, enums, local/git repository conditions, output-type shape, ARG definition shape, value names and scalar types) have one source of truth; semantic checks that JSON Schema cannot express (duplicates, cross-file references, path safety, reserved ARG names, regex compilation, value validation) remain in the loader/resolver.

## 12. Configure: environment variables

Packages own the **definitions** of configurable build arguments; `klepkg` owns the dialog and validation. Variable identifiers are package-scoped: `<local-package>/<ARG>`.

### Definitions

Each package's `ARG.yaml` declares its ARGs and may include configuration metadata:

- `prompt` / description;
- `type` — `string`, `secret`, `bool`, `path`, or `enum`;
- `default` — a non-secret default; package defaults may reference other ARGs in the same package via `${NAME}`;
- `required` — whether the dialog must obtain a value;
- `validate` — a regular expression;
- `enum` — allowed literal values for `type: enum`;
- `choices` — ordered `{name, value}` entries for `type: string`; selecting a name resolves to its `value`;
- `allow_custom` — whether arbitrary strings are accepted alongside named choices (default true; `false` restricts values to choice names/values).

Definitions contain no secret values and are reviewed like other package metadata.

### Bundle values and wiring

`bundle-config.yaml` (repository root, committed) is the single non-secret value file. Its `values` map contains:

- unqualified keys — bundle-local values and derived values (never prompted and not automatically passed to package builds);
- qualified keys `<local-package>/<ARG>` — package-variable overrides/wiring.

References use `${NAME}` within the current scope (package defaults resolve same-package ARGs; bundle scope resolves bundle-local values) and `${package/ARG}` from bundle scope. References resolve recursively with cycle detection. Explicit `bundle-config.yaml` values override package defaults. Secret-tainted values cannot flow into non-secret values, target fields, build ARGs, logs, or manifests.

### Dialog

`klepkg configure` is a kickstart-like, ordered prompt sequence over package-declared variables not supplied by expressions. Each interactive prompt displays the scoped `<local-package>/<ARG>` identifier alongside the package-provided description, or the identifier alone when no description is defined. Existing answers become the new defaults, so re-running is idempotent. Non-interactive modes include `--defaults`, `--answers FILE`, and environment-supplied values (`KLEPKG_<LOCAL>__<ARG>` or `KLEPKG_<ARG>`) for CI. Secret input is never echoed, is masked in output, and is excluded from logs.

`configure` is local: no network access, no Podman, no builds. It writes non-default non-secret overrides atomically to `bundle-config.yaml`, preserves bundle-local/derived and `${...}` entries, and rewrites the file deterministically (comments and hand-authored formatting are not preserved; documented in `configuration.md`).

### Storage and secrets

- Non-secret answers are written to committed `bundle-config.yaml` at the bundle root.
- Child bundle non-secret configuration relevant to imported packages/environments is inherited as namespaced defaults (`<bundle-alias>.<VALUE>` for bundle-local values and the parent-local package name for package values); the parent root `bundle-config.yaml` overrides it. Child secret stores are never read; only the top-level secret store exists.
- Secret answers are written to ignored `.klepkg/secrets/<local-package>/<ARG>` files with restrictive permissions (`0600` files, `0700` directories), or supplied at runtime by an external mechanism populating the same files. Each file contains the exact secret bytes.
- Secrets must never appear in ARG values, build manifests, logs, or committed files. Initialization does not consume configured secret values (§16, item 2).
- `klepkg check` checks that every required variable has a valid resolved value before a build plan is executed.

### Consumption

Resolved non-secret package values are passed to builds as ordinary `--build-arg` values. Secret-typed package ARGs are staged into the named `klepkg_secrets` build context and mounted read-only for `RUN` instructions; they never become ordinary build ARGs. Target `${...}` fields resolve bundle-local and qualified package values; referencing a secret-tainted value is an error.

Image-output packages that declare secrets emit an unconditional warning during `check`/`plan` and from the build executor because the final image rootfs may still contain secret material in a multi-stage recipe. The warning does not fail validation and image history is not omitted.

## 13. Deferred features

The following are deliberately deferred until the basic model works:

- additional matrix dimensions beyond target;
- optimized handling of target-independent artifacts such as source archives;
- remote artifact caches;
- distributed builds;
- runtime dependency resolution;
- automatic package/source update tooling;
- `init`-time prefetch / locked source cache and hermetic offline builds;
- machine-readable build plan output;
- signatures and trust policy;
- generalized artifact relocation or binary patching.

## 14. Tool end-to-end test fixture

The three-package scenario discussed earlier is suitable as an end-to-end test fixture for the tool, not as a required real bundle:

- `base`: produces `/data/base.txt`;
- `middle`: consumes `base`, verifies it, and adds `/data/middle.txt`;
- `app`: consumes `middle`, verifies inherited files, and adds `/data/app.txt`.

Each package can have Debian and Arch Containerfiles. The fixture should verify:

- all target-specific nodes build;
- bundle-local package renaming and dependency-context aliasing across repositories;
- family/platform filtering, mixed build-environment selection, cross-environment dependencies, and package-built base images from a source environment;
- all-packages and `TARGET=all` builds;
- dependencies receive the selected artifacts;
- a second `build` invocation does no work;
- changing a leaf package rebuilds only that package;
- changing a base package rebuilds its dependent chains;
- changing one target's Containerfile affects only that target branch;
- failed builds leave no successful stamp or apparently valid partial output;
- the build runs directly without GNU Make or generated executable build files.

### Testing philosophy

Prefer **one end-to-end test over ten unit tests**. Do not build a large suite of narrow, duplicative tests; happy-path behaviour is covered by the fixture above. Unit tests are used sparingly and only for **bad behaviour**: invalid schemas, malformed input, cycles, missing outputs, failed generation, bad diagnostics, and other error or failure paths.

## 15. Questions for the tool design

The next design pass should focus on:

1. Exact `bundle.yaml` (including its `targets` and `repositories` sections), `bundle-config.yaml`, `INFO.yaml`, and `ARG.yaml` schemas.
2. Validation rules and useful error messages.
3. Target/Containerfile selection and ARG precedence.
4. Dependency resolution and lock-file format (§16, item 6).
5. Named build-context layout and dependency artifact delivery.
6. Stamping, atomic publication, and artifact path conventions (§16, item 7).
7. Tool CLI boundaries, such as initialization, validation, inspection, and execution (§16, item 1).
8. ~~Implementation language and runtime dependencies.~~ Settled: Go, with static (`CGO_ENABLED=0`) releases for `linux/amd64` and `linux/arm64`.
9. Test strategy, including the end-to-end fixture above.
10. ~~How configured environment values are passed to packages.~~ Settled (§16, item 5): non-secret package values are build ARGs; secret values use per-file `.klepkg/secrets/` storage and read-only `klepkg_secrets` bind mounts, never ARGs.

## 16. Decisions on open questions

This section is the canonical record for decisions collected from the three repositories' TODO "Open decisions" / "Open questions" lists. Repository TODOs should link here instead of duplicating them. Items marked **deferred** are out of scope for the initial implementation unless explicitly requested.

### Bootstrap and configuration

1. **Host execution and bootstrap.** The checked-in bundle wrapper `./klepkgw` lazily downloads the static `.klepkg/tool/klepkg` binary (verifying downloads against the pinned SHA-256 in `klepkgw.conf`, unless `KLEPKG_FILE` supplies a local development binary) and invokes `klepkg` directly on the host; `klepkg init` owns repository materialization and lock creation via pure-Go go-git v6 (no Git CLI), supporting SHA-1 and SHA-256 repositories. All arguments are passed directly to `klepkg`; there are no bundle-specific wrapper commands. The wrapper may acquire the tool for any command. All `klepkg` commands run directly on the host — there is no bootstrap container, generated runner, or default container execution. A user who distrusts host execution can run the entire workflow inside their own development container; builds still require Podman, and nested Podman is not the default design. Only wrapper tool acquisition and `klepkg init` repository materialization may use network access; `configure`, `check`, and `plan` are offline and Podman-free once the tool is installed.
2. **Configuration ordering.** `./klepkgw init` does not create, update, or consume `bundle-config.yaml` or package ARG configuration. It may prompt for and store HTTPS token/basic git repository credentials in the ignored `.klepkg/secrets/_git/` namespace when a fetch requires authentication, reusing stored credentials on later runs. `./klepkgw configure` is an explicit step before `check`, `plan`, or `build` when configuration values are required; it preserves the `_git` namespace.
3. **Host bootstrap dependencies.** The host provides a POSIX shell, coreutils, `sha256sum`, and `curl` or `wget` for tool acquisition; no bootstrap image or root Makefile is used, and no host Git, YAML runtime, GNU Make, or preinstalled `klepkg` is required. Running `build` or `dist` requires the cached tool, Podman, and coreutils (including `sha256sum`). `clean` also requires the cached tool because it reads configured paths from `bundle.yaml`. Host archive tools such as `tar` and `zstd` are not required; packages create archives inside their Containerfile.
4. **Tool acquisition.** The canonical wrapper source lives at `klepkg/wrapper/klepkgw` with tests in `klepkg`; each bundle carries a self-contained checked-in copy and no `klepkg` command installs or updates it. The bundle wrapper lazily downloads the static binary to `.klepkg/tool/klepkg` (gitignored) and verifies downloads against the pinned per-architecture SHA-256 in `klepkgw.conf` before execution; an existing executable with the matching hash is cached without network access. When `KLEPKG_FILE` is supplied through the environment, the wrapper treats it as a trusted local development source and copies/atomically replaces `.klepkg/tool/klepkg` on every invocation without SHA-256 verification, architecture checks, or downloader prerequisites; a `KLEPKG_FILE` set only in `klepkgw.conf` is ignored. `klepkgw.conf` is a public shell-compatible file with environment-overridable defaults for `KLEPKG_VERSION`, `KLEPKG_BASE_URL`, `KLEPKG_SHA256_AMD64`, and `KLEPKG_SHA256_ARM64`; `tool_version` is not part of `bundle.yaml`. Release assets are raw per-architecture binaries (plus optional `SHA256SUMS`); there are no runtime archives, bootstrap image, runner protocol, or stage0 script. Signatures and trust policy remain deferred (§13).
5. **Configured values to packages.** Resolved non-secret package-scoped values are passed as ordinary build ARGs from `ARG.yaml` definitions and `bundle-config.yaml`. Secret-typed package-scoped values are stored as per-secret files under `.klepkg/secrets/<local-package>/<ARG>` and staged by the build executor into a named `klepkg_secrets` build context; recipes consume them with a read-only bind mount, never as build ARGs. Image outputs that declare secrets emit an unconditional warning because the tool cannot verify that the published image rootfs is free of secret material.

### Resolution and output

6. **Lock data.** Design during schema work: versioned, deterministic YAML with repository name, source, requested ref, resolved commit, and schema version. Existing locks never follow moved tags; explicit update via `./klepkgw init --update`.
7. **Artifact and manifest paths.** `bundle.yaml` may set optional `paths.build`, `paths.out`, and `paths.dist` (defaults `build`, `out`, and `dist`), validated as distinct, non-overlapping bundle-relative paths that do not collide with `.klepkg` or bundle inputs. Build paths are `<paths.build>/<target-slug>/<build-environment>/<local-package>/` and published paths are `<paths.out>/<target-slug>/<build-environment>/<local-package>/`, with stamps, file/image artifacts, and `manifest.json` recording local identity, version/revision, artifact/build platform, build environment, and source provenance. Child bundle `paths` are ignored.
8. **Machine-readable build plan.** Deferred. `klepkg plan` provides human-readable inspection from the same deterministic in-memory resolved plan.
9. **Package/target/environment selection.** Targets are canonical artifact platforms derived from explicit package Containerfile selectors. `./klepkgw build --package <name>` uses `default_target`; omitting `--package` builds all compatible packages for `--target`; `--target all` selects all targets. Each requested package/target selects its unique allowed host-native environment, or `--build-environment <name>` must be allowed explicitly; different packages may use different environments in one invocation. Unknown selections fail explicitly.

### Source fetch and raw outputs

10. **Source fetch.** Download inside the Containerfile initially; build-time source fetch is allowed. Pin the release URL, version, and hardcoded SHA-256 together in committed package metadata; update all three together. `init`-time prefetch / locked source cache and hermetic offline builds are deferred.
11. **Output contract.** Raw single-file outputs are published byte-identically, not wrapped in `.tar.zst`. Dependents selecting such an artifact receive a file, not an extracted tree.


### Naming, contexts, and build mechanics

13. **Bundle-local package names.** Bundle package selections are nested under their repositories. `local_name` optionally renames a selected package; local names must be unique across the bundle. `rename_dependencies` maps a dependency name written in a package `INFO.yaml` to a final local package name, one step with no chaining. Package-level rules override repository-level rules (including identity rules that opt out); package `INFO.yaml` dependencies contain package names only, with no repository references. The Containerfile dependency alias remains based on the dependency name written in `INFO.yaml`, so bundle renames are transparent to package recipes.
14. **Dependency contexts and artifact-only output.** Package `overlay/` is the main build context (no copy), Containerfiles are passed with `-f`, and dependency package outputs are named build contexts rooted at `<paths.out>/<target-slug>/<build-environment>/<local-package>/` under aliases `deps_<dependency-name>`. Dependents receive published artifact files rather than extracted trees. For `output_type: rootfs` packages final Containerfile stages must be artifact-only; builds use local Podman `--output type=local,dest=...` (remote Podman not supported) and no image tags, `podman create`, or `podman cp`. Image outputs are the explicit exception per §16 item 16. The build executor holds the resolved graph and implements per-node invocation, cleanup, export validation, output copying, manifests, and atomic publication. It performs no host archiving.

15. **Bundle and package schemas.** Structural validation for `bundle.yaml`, package `INFO.yaml` and `ARG.yaml`, and `bundle-config.yaml` is driven by embedded draft 2020-12 JSON Schemas; `klepkg schema [bundle|info|arg|bundle-config]` prints those exact bytes. Non-expressible semantic rules remain in the loader/resolver, while all schema-expressible constraints are enforced through the same schema rather than duplicated in Go.
16. **Package output types, target compatibility, and environment selection.** Package `INFO.yaml` declares `output_type: rootfs` (default) or `image`. Rootfs packages keep the artifact-only `--output type=local` contract and require explicit single-file outputs produced by the Containerfile; output paths/filenames expand reserved target variables per node. Only image packages may omit `outputs`, yielding one implicit artifact named after the package. Image packages have exactly one image output (explicit or implicit), require artifact platform equal to build platform, save an OCI archive, and record tag/hash. A build environment may use `base` to reference a selected package's sole image output built under its `source_environment` with the same build platform; consumers use that source node's build key, not the OCI archive digest, as their base identity. Targets are derived artifact platforms; explicit package `containerfiles` entries define family/artifact/build platform support with tuple-collision validation. Repository and package selections may restrict allowed environments as unordered lists, with package lists replacing repository defaults. The build executor selects environments per package and artifact target for the host platform, allowing mixed-environment builds; explicit `--build-environment` must be allowed. Dependencies prefer the same environment and may resolve in another allowed environment only when the dependency declaration sets `allow_cross_environment: true`, preserving artifact target and build platform. Incompatible package/target/env variants are skipped where unrestricted or rejected when disallowed, incompatible dependencies are errors, and a package realizable by no allowed environment is an error.

17. **Bundle composition.** A bundle may compose child bundles via an optional `bundles:` map with explicit `local` (inside the parent root) or `git` sources and explicit package/environment import lists (`name` plus optional parent `local_name`). Imports are flattened into one plan using parent-local package/environment names; imported package dependencies must be imported explicitly, imported environment base references must map to imported entities, and package environment allowlists are mapped through imported environments. Imported package dependency resolution rules are preserved and remapped; duplicate underlying imports, name collisions, and composition cycles are errors. Child non-secret config values relevant to imported entities are inherited as namespaced defaults and overridden by the top-level `bundle-config.yaml`; `configure` sees the composed definitions and writes only top-level overrides. Child wrapper/default target, child lock files, legacy generated files, child `paths`/build/out directories, and child secrets are ignored. `init` recursively materializes git child bundles and nested repositories under the top-level workspace and writes one authoritative recursive `repositories.lock`; `--update` refreshes the whole tree and failures leave the old lock untouched. Offline `check`, `plan`, `build`, and `dist` require nested resources to be initialized.

18. **Repository package paths.** A package selection may set an optional `path` relative to its repository root (for example `github/ls-go`), allowing packages to live in repository subdirectories while `name` remains a single safe identifier that must match `INFO.yaml`'s `name`. When omitted, `path` defaults to `name`. Paths consist of safe `/`-separated segments, must remain within the repository root, and may not escape via symlinks. Package identity, local names, configuration scoping, dependency rules, and build/out subdirectories remain based on package and local names, not directory paths.

19. **Resolved versions and flat export.** `INFO.yaml` `version` may reference a same-package ARG via `${ARG}`; config overrides resolve before node construction, while `revision` remains literal. Publication keeps the structured `out/` interface unchanged; each output may set a separate `export_filename` for flat export, expanded with resolved `${KLEPKG_PACKAGE_VERSION}` and platform placeholders. `klepkg dist [--target <platform|all>]` builds the required nodes for exported packages on the selected target and atomically replaces `<paths.dist>/` with exported files. Packages marked `exported: false` are omitted from dist export while still building when needed as dependencies or base images. Export filenames must be unique among exported nodes that can be selected together; image archives are exported by filename change only while retaining their internal OCI tag.

20. **OCI export.** Optional bundle `oci_export` (`enabled` and required non-empty `prefix` when enabled) automatically loads selected exported `output_type: image` archives into local Podman storage after successful dist builds, tagging `<prefix><name>:<version>` using the package image output's literal `name`. No separator is inserted, and neither `latest` nor the platform is appended. `check`/`plan` validate the resulting OCI repository and tag and reject duplicates among co-selectable nodes. Export is a phase of `klepkg dist` (not `klepkg build`), reruns from published archives on no-op dist rebuilds, leaves the previous distribution and successful package stamps intact if export fails, and cleans only temporary archive tags; final images survive `klepkg clean`.
21. **Explicit stale-cache acceptance.** Repeatable `--accept-stale-cache <local-package>` on `plan`, `build`, and `dist` accepts an existing valid cached result for the named package despite a changed build key. The cached stamp key is preserved so unchanged dependents and package-built base-image consumers remain cached; the requested package must be in the selected closure, and a missing or damaged cached result for a changed key is an error. Execution warns when a key mismatch is bypassed, and `plan` marks the requested nodes.

## 17. Implementation reference

The initial implementation uses:

- Go with `gopkg.in/yaml.v3` strict decoding (`KnownFields`, single document), embedded draft 2020-12 JSON Schemas for `bundle.yaml`, `INFO.yaml`, `ARG.yaml`, and `bundle-config.yaml`, and a pure-Go JSON Schema validator;
- Go unit tests plus a black-box Python 3.13 + uv + pytest + Ruff end-to-end suite driving the compiled CLI;
- CLI commands `init`, `configure`, `check`, `plan`, `build`, `dist`, `clean`, and `schema [bundle|info|arg|bundle-config]`, with `--root` where applicable;
- all commands accept `--log-level <error|warn|info|debug>` before or after the command; `KLEPKG_LOG_LEVEL` supplies the default (`info` when unset), explicit flags override it, and the later placement wins when both are used; levels gate `klepkg` diagnostics on stderr only, leaving command stdout and Podman output intact, while errors and image-package secret warnings remain unconditional;
- package source identity `repository:source-package` in bundle selections, with an optional repository-relative `path` (defaulting to the package name) for packages stored in repository subdirectories; bundles assign unique local package names with optional `local_name` and repository/package `rename_dependencies` rules; package `INFO.yaml` dependencies use package names only (no repository qualification);
- fixed `.klepkg/` state root holding `tool/`, `secrets/` (package secrets plus `_git/` credentials keyed by credential-free repository URL hash), and `repos/`, plus optional `bundle.yaml` `paths.build`/`paths.out`/`paths.dist` (defaults `build`/`out`/`dist`) validated for safety and collisions; build paths `<paths.build>/<target-slug>/<build-environment>/<local-package>/` and published paths `<paths.out>/<target-slug>/<build-environment>/<local-package>/`;
- output `path`/`filename` fields expand reserved `${KLEPKG_BUILD_*}` and `${KLEPKG_ARTIFACT_*}` placeholders per build node; `version` resolves same-package `${ARG}` references; `export_filename` expands platform and `${KLEPKG_PACKAGE_VERSION}` placeholders; expanded paths and filenames are revalidated;
- authenticated HTTPS git materialization via pure-Go go-git basic auth: repository/bundle URLs with embedded credentials are rejected; `init` prompts on demand for token or username/password credentials keyed by source URL, verifies before storing under `.klepkg/secrets/_git/<sha256-of-url>/`, reuses stored credentials, re-prompts on rejection, redacts secrets from errors/logs, and keeps credentials out of `.git/config`, locks, and committed files;
- one stamp per local package/target/build-environment node at `<paths.build>/<target-slug>/<build-environment>/<local-package>/.stamp`;
- file artifact `<paths.out>/<target-slug>/<build-environment>/<local-package>/<artifact>/<filename>` (recipe-produced bytes copied unchanged), image artifact `<paths.out>/<target-slug>/<build-environment>/<local-package>/<artifact>.oci.tar`, optional local Podman export `<prefix><name>:<version>` for image outputs, and `manifest.json` with local, resolved version/revision, platform/environment, and source provenance;
- dependency packages exposed as named Podman build contexts `deps_<dependency-name>=<paths.out>/<target-slug>/<build-environment>/<local-package>/`; published artifact files are consumed directly without host extraction;
- artifact-only final Containerfile stages for `output_type: rootfs` packages built with local Podman `--output type=local,dest=...`, using the package overlay directly as main context and `-f` for the Containerfile;
- package `INFO.yaml` JSON Schema with required explicit `containerfiles` selectors, derived artifact targets, explicit single-file rootfs outputs with reserved target-variable placeholders, and `output_type: image` archives consumed through package-built base images;
- direct Go build executor for `build`/`dist`/`clean`: resolves the current bundle, selects environments per package/target, schedules independent nodes with `--jobs`, computes build keys, stages secrets, invokes local Podman, validates outputs, writes manifests, atomically publishes outputs, performs flat dist publication and OCI load/tag export, supports repeatable `--accept-stale-cache` reuse without rewriting stamps, and removes legacy `.klepkg/generated/` on clean; `plan` renders the same selected graph without executing anything and stays read-only unless `--graph <file.svg>` atomically writes the selected SVG graph;
- explicit bundle composition (`bundles:` with package/environment imports), flattened shared loader/resolver with remapped dependency rules and environment allowlists, inherited config defaults with top-level overrides, recursive init and recursive lock tree, scoped nested workspace paths, and offline loading from initialized nested resources;
- a stable bundle wrapper (`klepkgw`) that lazily acquires the pinned tool and passes every command and argument directly to `klepkg`, with no bundle-specific actions, generated Makefile, or generated shell helper;
- a bundle `klepkgw` wrapper whose canonical source is `klepkg/wrapper/klepkgw` and whose tests live in `klepkg`; it lazily downloads `.klepkg/tool/klepkg`, verifies downloads using pins in `klepkgw.conf`, re-copies environment-supplied `KLEPKG_FILE` development binaries without hash checks, and passes every command and argument directly to it, with all `klepkg` commands executed directly on the host (repository materialization uses pure-Go go-git v6 with SHA-1/SHA-256 support).

Builds require the cached tool and local Podman supporting `--build-context` and `--output`; GNU Make is not required. Host archive tools are not required; packages create archives inside their Containerfile.
