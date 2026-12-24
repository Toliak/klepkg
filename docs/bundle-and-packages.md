# Bundle and package format

`bundle.yaml`, package `INFO.yaml` and `ARG.yaml`, and `bundle-config.yaml`
are validated against embedded draft 2020-12 JSON Schemas
(`internal/schema/bundle.schema.json`, `info.schema.json`, `arg.schema.json`,
and `bundle-config.schema.json`), which are the structural source of truth for
unknown fields, required properties, name patterns, enums, target base
alternatives, output-type constraints, ARG definitions, and configuration
values. The loader/resolver additionally enforces semantic rules that JSON
Schema cannot express, such as duplicate names, references between selected
packages, reserved ARG names, regex compilation, and path safety.
`klepkg schema [bundle|info|arg|bundle-config]` works outside a bundle and
writes the exact embedded schema to stdout, for example:

```sh
./klepkgw klepkg:schema info > info.schema.json
./klepkgw klepkg:schema arg > arg.schema.json
./klepkgw klepkg:schema bundle-config > bundle-config.schema.json
```

## Bundle files

- `bundle.yaml` — single declarative configuration: package references,
  reusable `build_environments` (`build_platform`, `family`, and either a pinned
  base image or a package-built image reference), `repositories`, optional
  composed `bundles`, default target, and optional `paths` (`build`/`out`/`dist`)
- `bundle-config.yaml` — committed non-secret configuration values and wiring
  expressions keyed by bundle-local value name or `<local-package>/<ARG>`
- `repositories.lock` — resolved external repository revisions
- `klepkgw` — stable wrapper copy; canonical source at `wrapper/klepkgw`
- `klepkgw.conf` — shell-compatible tool version, release URL, and
  per-architecture hashes
- `.klepkg/` — ignored fixed state root:
  - `.klepkg/tool/klepkg` — downloaded tool
  - `.klepkg/secrets/<local-package>/<ARG>` — per-secret files, mode `0600`
  - `.klepkg/repos/` — materialized external repositories
  - `.klepkg/generated/Makefile` and `.klepkg/generated/klepkg-build.sh` —
    generated build files
- `packages/` — optional bundle-local packages
- `bundles/` — optional bundle-local child bundles
- `<paths.build>/`, `<paths.out>/`, and `<paths.dist>/` — build state, published
  artifacts, and flat exports (defaults `build`, `out`, and `dist`, configurable
  through `bundle.yaml` `paths`)

## Bundle declarations

Package selections live under each repository in `bundle.yaml` and form the
exhaustive set of packages in the build plan. Build dependencies are not
selected automatically: every transitive dependency must also be listed.
Packages present in a repository but omitted from the bundle are ignored.
`repositories.lock` pins external repository revisions. Secret-typed package
arguments live in `.klepkg/secrets/<local-package>/<ARG>` and are consumed by
recipe `RUN --mount=type=bind,from=klepkg_secrets,source=<ARG>,...` instructions;
image-output packages that declare secrets emit an unconditional warning because
the tool cannot verify the final image rootfs is clean.

The optional top-level `paths` mapping selects bundle-relative `build`, `out`,
and `dist` roots; omitted fields default to `build`, `out`, and `dist`. All
paths must be safe, pairwise distinct, non-overlapping, free of symlink escapes,
and must not overlap `.klepkg` or configured bundle inputs. Child bundle `paths`
are ignored.

A package selection may set `path` to a repository-relative directory such as
`github/ls-go`; when omitted it defaults to `name`. `name` remains the package
identifier and must match the package's `INFO.yaml`, while `path` may use
nested safe path segments to organize packages in repository subdirectories.
Paths must stay within the repository root and may not escape via symlinks.

A target is an artifact platform such as `linux/amd64` or `linux/arm64`;
targets are derived from the explicit package Containerfile selectors and must
be realizable by at least one build environment. `default_target` must name a
derived target.

A build environment's `base` references a selected package's sole image output
and names a `source_environment` with the same `build_platform` that builds it.
Repositories and package selections may set unordered `environments: [...]`
allowlists; package lists replace repository defaults, and the base-image
package must allow its source environment.

Each selected package has a bundle-local name (defaulting to its source name)
and an optional `local_name`. Local names must be unique across the bundle.
Repository-level and package-level `rename_dependencies` rules map dependency
names written in `INFO.yaml` to final local package names; package rules
override repository rules. Package dependency entries contain package names
only, without repository qualification. A dependency may set
`allow_cross_environment: true` to permit resolution in another allowed build
environment when no same-environment variant exists.

## Composed bundles

A bundle may import explicit packages and build environments from child bundles
under `bundles:`. Each child is a `local` path contained within the parent
bundle root or a pinned `git` repository (`url` and optional `ref`). Imports
list child bundle-local names and optional parent `local_name` values:

```yaml
bundles:
  bases:
    type: local
    path: bundles/bases
    packages:
      - name: image-base
        local_name: base-image
    environments:
      - name: debian-amd64
        local_name: base-debian-amd64
```

Only listed packages and environments are imported. The child bundle is loaded
recursively and its exported names are remapped into the parent namespace.
Imported package dependencies must also be imported; imported environment base
references must map to imported packages/environments; package environment
allowlists are intersected with imported environments. Name collisions,
duplicate underlying imports, and composition cycles are errors. Child
`default_target`, `paths`/build/out directories, wrapper files, generated
files, child `repositories.lock`, and child secrets are ignored.

Child non-secret configuration values relevant to imported packages/environments
are inherited as namespaced defaults and overridden by the parent's
`bundle-config.yaml`. `init` recursively materializes child bundles and their
repositories under the top-level `.klepkg/repos/` workspace and writes a recursive
`repositories.lock`; `check` and `generate` load the composition offline from
those initialized resources. Contributing child bundle and configuration files
are included in generated build prerequisites.

## Package definitions

A package contains `INFO.yaml`, optional `ARG.yaml`, explicitly selected
Containerfiles, and optional `overlay/`.

`INFO.yaml` requires explicit `containerfiles` entries; each entry pairs a file
with a `family`, supported `artifact_platforms`, and supported
`build_platforms`. Compatibility and Containerfile selection are derived from
those entries; overlapping Cartesian entries for the same `(family,
artifact_platform, build_platform)` are errors. `version` may reference a
same-package ARG (`version: ${PINP_VERSION}`); configured values resolve before
build nodes are created. `revision` remains literal.

`output_type` is `rootfs` (default) or `image`. Rootfs packages must end in an
artifact-only stage because builds use local Podman `--output`; they must
declare explicit single-file `outputs` (`mode: raw`, the default) produced by
the Containerfile. Output `path` and `filename` support reserved
`${KLEPKG_BUILD_*}` and `${KLEPKG_ARTIFACT_*}` placeholders expanded per node.
Optional `export_filename` controls the flat export basename and additionally
supports `${KLEPKG_PACKAGE_VERSION}`; it is separate from `filename` so
dependency context paths stay stable across version bumps. The tool publishes
those files byte-identically and creates no archives on the host; recipes that
need archives create them inside the Containerfile.

Image packages declare or imply exactly one `mode: image` output and require the
target artifact platform to equal the selected build platform; the build saves
an OCI archive under `<paths.out>/` for use as a package-built base image. Image
outputs require a literal `name` used for optional Podman export (an implicit
output defaults its name to the package name), and may set `export_filename`
(default `<output>.oci.tar`); flat export only renames the archive and does not
change its embedded OCI tag.

With `oci_export.enabled: true` in `bundle.yaml`, every selected image package is
also loaded into local Podman storage after a successful build and tagged as
`<oci_export.prefix><output.name>:<resolved version>` with no inserted slash,
`latest` tag, or platform suffix. The prefix is required when enabled and the
combined reference is validated during `check` and `generate`; duplicate
references that can be selected together are rejected. Export is a post-build
phase of the generated `build` target, so it also runs for no-op rebuilds using
the published archive and preserves successful package stamps if only the
Podman load/tag step fails. Final tagged images are left in Podman storage by
`bundle:clean`.

Recipes receive both `KLEPKG_BUILD_PLATFORM`/`KLEPKG_BUILD_OS`/`KLEPKG_BUILD_ARCH`
(and variant) and
`KLEPKG_ARTIFACT_PLATFORM`/`KLEPKG_ARTIFACT_OS`/`KLEPKG_ARTIFACT_ARCH` (and
variant) as reserved build arguments. Native and cross builds share one target
per artifact platform. Each requested package and target selects the unique
allowed build environment matching the host platform; multiple host matches
require explicit `BUILD_ENVIRONMENT=<name>`, which must be allowed for every
requested package. Different packages may therefore build in different
environments in one invocation.

Build paths are `<paths.build>/<target-slug>/<build-environment>/<local-package>/`
and published paths are
`<paths.out>/<target-slug>/<build-environment>/<local-package>/`. Flat exports
are written directly under `<paths.dist>/` by filename using each output's
`export_filename`; export filenames must be unique among nodes selected together, so
multi-target packages normally include `${KLEPKG_ARTIFACT_ARCH}` (or another
platform placeholder).

## Dependency handoff

Dependency packages are passed as named Podman build contexts
`deps_<dependency-name>=<paths.out>/<target-slug>/<build-environment>/<local-package>/`.
The package Containerfile consumes them with `COPY --from=deps_<dependency-name>`
or `RUN --mount=...`; artifacts are files at `<artifact>/<filename>`. The tool
does not copy or pre-extract dependency trees.

Dependencies keep the same artifact target and build platform and prefer the
consumer's environment; another allowed environment is used only when the
dependency opts in with `allow_cross_environment: true`. A dependency may select
only the artifacts it needs.

## Generated build files

`klepkg generate` writes `.klepkg/generated/Makefile` and its deterministic sibling
`.klepkg/generated/klepkg-build.sh`. The Makefile contains the resolved graph, stamp
prerequisites, and per-node build invocations; the helper owns cleanup, secret
context staging, Podman invocation, output validation, file copying, manifest
generation, atomic publication, flat `dist` publication, and a `clean` command
for the configured build/out/dist roots embedded at generation time. The
generated `dist` target builds the selected `TARGET` (default target, or
`TARGET=all`) and replaces `<paths.dist>/` atomically. `bundle:clean` invokes that helper
and then removes `.klepkg/generated/`, preserving `.klepkg/tool`,
`.klepkg/secrets`, and `.klepkg/repos`; if the helper is absent it can only
remove generated files and reports the limitation. No archiving is performed on the host. Both
files execute without `klepkg` and must not be edited by hand. Packages with
secret arguments receive them through a staged `klepkg_secrets` named build
context and read-only bind mounts, never as build ARGs; secret files are stamp
prerequisites and Podman's bind-mount checksum handles per-`RUN` cache
invalidation.
