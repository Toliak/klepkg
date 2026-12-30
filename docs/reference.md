# Reference

Field tables for the YAML files plus command and path lookup. The embedded JSON
Schemas remain the authoritative structural definition:

```sh
./klepkgw schema bundle > bundle.schema.json
./klepkgw schema info > info.schema.json
./klepkgw schema arg > arg.schema.json
./klepkgw schema bundle-config > bundle-config.schema.json
```

## Files

| File | Role |
|---|---|
| `bundle.yaml` | Bundle structure, package selections, build environments, repositories, optional composition, paths, OCI export |
| `bundle-config.yaml` | Committed non-secret configuration overrides and `${...}` wiring |
| `repositories.lock` | Generated resolved revisions for external repositories and child bundles; commit after `init` |
| `packages/<dir>/INFO.yaml` | Package metadata, selectors, dependencies, outputs |
| `packages/<dir>/ARG.yaml` | Optional package argument definitions |
| `packages/<dir>/overlay/` | Optional Podman build context |
| `.klepkg/tool/klepkg` | Downloaded, verified tool binary |
| `.klepkg/secrets/<local-package>/<ARG>` | Raw secret files, mode `0600`, directories `0700` |
| `.klepkg/secrets/_git/<url-hash>/` | Stored HTTPS git credentials (`source`, `method`, `username`, `secret`), mode `0600` files and `0700` directories |
| `.klepkg/repos/` | Materialized external repositories and child bundles |

## `bundle.yaml`

Top level:

| Field | Type | Required | Meaning |
|---|---|---|---|
| `schema` | `1` | yes | Bundle schema version. |
| `default_target` | platform | yes | Target used when `--target` is omitted; must be derived from package selectors. |
| `paths` | object | no | Bundle-relative `build`, `out`, `dist` roots (defaults `build`, `out`, `dist`). Must be safe, distinct, non-overlapping, and not overlap inputs or `.klepkg`. |
| `oci_export` | object | no | Automatic Podman export of image packages by `dist`. |
| `build_environments` | map | yes | Build environments keyed by name (at least one). |
| `repositories` | map | yes | Package repositories keyed by name. |
| `bundles` | map | no | Composed child bundles keyed by alias. |

`platform`: `os/arch` or `os/arch/variant`, lowercase, e.g. `linux/amd64`.

`oci_export`:

| Field | Type | Required | Meaning |
|---|---|---|---|
| `enabled` | bool | yes | Enable load/tag of selected image packages during `dist`. |
| `prefix` | non-empty string without whitespace | when `enabled: true` | Literal prefix concatenated with the image output `name`. No `/` is inserted. |

`build_environments.<name>`:

| Field | Type | Required | Meaning |
|---|---|---|---|
| `build_platform` | platform | yes | Container execution platform. |
| `family` | name | yes | Recipe compatibility family matched against `containerfiles[].family`. |
| `base_image` | string | one of `base_image`/`base` | External builder image; may reference non-secret variables. |
| `base.package` | name | with `base` | Selected package with `output_type: image` whose sole image output is the builder base. |
| `base.source_environment` | name | with `base` | Environment that builds the base package; must have the same `build_platform`; the package must allow it. |

`repositories.<name>`:

| Field | Type | Required | Meaning |
|---|---|---|---|
| `type` | `local` \| `git` | yes | Repository source type. |
| `path` | string | for `local` | Bundle-relative repository path. |
| `url` | string | for `git` | Git repository URL. |
| `ref` | string | no | Git revision; empty defaults to HEAD; `init` locks it. |
| `environments` | name list | no | Default allowed environments for packages in this repository; omitted means any compatible environment. |
| `packages` | selection list | no | Exhaustive selections from this repository. |
| `rename_dependencies` | map name→name | no | Dependency-name remap to final local package names. |

Package selection (`repositories.<name>.packages[]`):

| Field | Type | Required | Meaning |
|---|---|---|---|
| `name` | name | yes | Package name in the repository; must match `INFO.yaml` `name`. |
| `path` | bundle path | no | Repository-relative package directory; defaults to `name`. |
| `local_name` | name | no | Bundle-local name; defaults to `name`; must be unique. |
| `environments` | name list | no | Allowed environments; replaces the repository allowlist. |
| `rename_dependencies` | map name→name | no | Package-level remap; overrides repository rules. |

`bundles.<alias>`:

| Field | Type | Required | Meaning |
|---|---|---|---|
| `type` | `local` \| `git` | yes | Child bundle source type. |
| `path` | string | for `local` | Bundle-relative child path, contained in parent root. |
| `url` | string | for `git` | Child bundle Git URL. |
| `ref` | string | no | Git revision; empty defaults to HEAD; locked by `init`. |
| `packages` | import list | at least one of `packages`/`environments` | Child packages to import; each has required `name` and optional `local_name`. |
| `environments` | import list | at least one of `packages`/`environments` | Child environments to import; same import fields. |

Only imported entities are visible. Imported dependencies and base references
must map to imported entities. Child config values become namespaced inherited
defaults (`<alias>.<VALUE>` and `<parent-local-package>/<ARG>`), overridden by
the top-level `bundle-config.yaml`.

## `INFO.yaml`

| Field | Type | Required | Meaning |
|---|---|---|---|
| `schema` | `1` | yes | Package schema version. |
| `name` | name | yes | Package identifier; must match the bundle selection `name`. |
| `version` | non-empty string | yes | Package version; may reference a same-package ARG (`${VERSION}`). |
| `revision` | string | no | Literal package revision. |
| `output_type` | `rootfs` \| `image` | no | Output contract; defaults to `rootfs`. |
| `outputs` | map | required for rootfs | Named outputs; rootfs requires at least one, image allows at most one (omitted gives one implicit output named after the package). |
| `build_dependencies` | list | no | Build-time package dependencies. |
| `containerfiles` | list | yes | Explicit recipe selectors; at least one. |

`containerfiles[]`:

| Field | Type | Required | Meaning |
|---|---|---|---|
| `file` | non-empty string | yes | Package-relative Containerfile path. |
| `family` | name | yes | Recipe family; must match the selected environment's `family`. |
| `artifact_platforms` | platform list | yes | Artifact platforms this selector produces. |
| `build_platforms` | platform list | yes | Build platforms this selector supports. |

Overlapping entries for the same `(family, artifact_platform, build_platform)`
are errors.

`build_dependencies[]`:

| Field | Type | Required | Meaning |
|---|---|---|---|
| `package` | name | yes | Dependency package name as written in `INFO.yaml` (no repository qualification). |
| `outputs` | name list | no | Dependency outputs to hand over; omitted means all. Image outputs are rejected. |
| `version` | string | no | Optional version string; accepted for metadata, not used for resolution. |
| `allow_cross_environment` | bool | no | Allow resolving in another allowed environment if no same-environment variant exists; default `false`. |

Rootfs output (`outputs.<artifact>`):

| Field | Type | Required | Meaning |
|---|---|---|---|
| `path` | non-empty string | yes | Absolute file path inside the exported rootfs; supports reserved platform placeholders. |
| `mode` | `raw` | no | Must be `raw` (default). |
| `name` | — | forbidden | Only valid on image outputs. |
| `filename` | string | no | Published basename and dependency-context path; defaults to basename of `path`; supports reserved platform placeholders. |
| `export_filename` | string | no | Flat `dist` name; defaults to `filename`; supports `${KLEPKG_PACKAGE_VERSION}` and reserved platform placeholders. |

Image output (`outputs.<artifact>` with `output_type: image`):

| Field | Type | Required | Meaning |
|---|---|---|---|
| `mode` | `image` | yes | OCI image archive output. |
| `name` | OCI repository name | yes | Local image name used for `oci_export`. |
| `export_filename` | string | no | Flat `dist` name; defaults to `<output-key>.oci.tar`; archive internal tag is unchanged. |

## `ARG.yaml`

| Field | Type | Required | Meaning |
|---|---|---|---|
| `schema` | `1` | yes | ARG schema version. |
| `args` | map name→spec | yes | ARG definitions keyed by ARG name. |

`args.<ARG>`:

| Field | Type | Required | Meaning |
|---|---|---|---|
| `prompt` | string | no | Interactive prompt label. |
| `type` | `string` \| `secret` \| `bool` \| `path` \| `enum` | no | Value type; defaults to `string`. |
| `default` | string | no | Non-secret default; supports same-package `${NAME}` references. Must be empty/omitted for secrets. |
| `required` | bool | no | Whether a non-empty value is required; defaults to `false`. |
| `validate` | regex string | no | Regex the resolved value must match. |
| `enum` | string list | for `type: enum` | Strict allowed literal values; non-empty. |
| `choices` | list of `{name, value}` | no | Named choices; selecting `name` resolves to `value`. |
| `allow_custom` | bool | no | Whether values outside `choices` are accepted; defaults to `true`; `false` requires non-empty `choices`. |

ARG names must not start with reserved `KLEPKG_`. `BASE_IMAGE` is also reserved.
ARG definitions are scoped by the bundle-local package name as
`<local-package>/<ARG>`.

## `bundle-config.yaml`

| Field | Type | Required | Meaning |
|---|---|---|---|
| `schema` | `1` | yes | Config schema version. |
| `values` | map string→string | yes | Non-secret values keyed by bundle-local name or `<local-package>/<ARG>`; values may contain `${...}` references. |

Unqualified keys are bundle-local values (never prompted, never passed as ARGs).
Qualified keys override package defaults. Secret-typed variables must not appear
here. Reference cycles, undefined references, and secret-to-non-secret flow are
errors.

## Reserved ARGs and placeholders

| Name | Supplied to | Value |
|---|---|---|
| `BASE_IMAGE` | Containerfile ARG | Builder base reference from the selected environment. |
| `KLEPKG_BUILD_PLATFORM` / `_OS` / `_ARCH` / `_VARIANT` | Containerfile ARG and output `path`/`filename`/`export_filename` | Execution platform parts. |
| `KLEPKG_ARTIFACT_PLATFORM` / `_OS` / `_ARCH` / `_VARIANT` | Containerfile ARG and output `path`/`filename`/`export_filename` | Artifact platform parts. |
| `KLEPKG_PACKAGE_VERSION` | output `export_filename` only | Resolved package version. |

## Paths

`<target-slug>` is `os-arch` or `os-arch-variant` (for example `linux-amd64`).

| Path | Meaning |
|---|---|
| `<paths.build>/<target-slug>/<build-environment>/<local-package>/` | Node working state, stamp, manifests. |
| `<paths.out>/<target-slug>/<build-environment>/<local-package>/<artifact>/<filename>` | Published rootfs artifact files. |
| `<paths.out>/<target-slug>/<build-environment>/<local-package>/<output-key>.oci.tar` | Published image archive unless `export_filename` overrides its name. |
| `<paths.dist>/<export_filename>` | Flat export produced by `dist`. |

Dependency contexts are passed as
`deps_<dependency-name>=<published package directory>`; the dependency name is
the one written in the consuming package's `INFO.yaml`.

## Commands

| Command | Flags | Notes |
|---|---|---|
| `init` | `--root <dir>`, `--update` | Materializes repositories and child bundles; prompts for and stores HTTPS git credentials when needed; writes `repositories.lock`. Only command that may fetch repositories. |
| `configure` | `--root <dir>`, `--defaults`, `--answers <file>` | Offline and Podman-free; writes non-secret overrides and secret files. |
| `check` | `--root <dir>` | Read-only, offline, no Podman. |
| `plan` | `--root <dir>`, `--package`, `--target`, `--build-environment`, `--jobs`, `--graph <file.svg>`, `--accept-stale-cache <package>` | Same selection as `build`; prints operations, including intended `dist` OCI export, without executing. `--accept-stale-cache` is repeatable and marks the requested nodes. Read-only unless `--graph` atomically writes the selected dependency and target-artifact graph as SVG (SVG only; path resolved from the invocation directory with its parent already present; offline, no Podman, no build state). |
| `build` | `--root <dir>`, `--package`, `--target`, `--build-environment`, `--jobs`, `--accept-stale-cache <package>` | Builds selected packages and publishes structured `out/` artifacts without exporting OCI images. `--target` defaults to `default_target`; `all` selects every derived target; `--jobs` defaults to available CPUs. `--accept-stale-cache` is repeatable, requires a selected package with an existing valid cached result, preserves its stamp key, and warns when a changed key is bypassed. |
| `dist` | `--root <dir>`, `--target`, `--build-environment`, `--jobs`, `--accept-stale-cache <package>` | Builds selected nodes, atomically replaces `paths.dist`, and loads/tags selected OCI images when `oci_export` is enabled; no `--package`. `--accept-stale-cache` behaves as for `build`. |
| `clean` | `--root <dir>` | Removes build/out/dist and legacy `.klepkg/generated/`; preserves tool, secrets, repos, and exported Podman images. |
| `schema` | `[bundle\|info\|arg\|bundle-config]` | Prints an embedded JSON Schema to stdout. |
| `completion` | `zsh` | Prints a zsh completion function to stdout; offline, read-only, no Podman. Covers `klepkg` and `klepkgw`; wrapper dynamic values use only a cached tool. |
| `--version`, `--help` | — | Version and usage. |

Every command accepts `--log-level <error|warn|info|debug>` either before or
after the command. `KLEPKG_LOG_LEVEL` sets the default (`info` when unset); an
explicit flag overrides it, and if both placements are used the later flag
wins. Levels gate `klepkg` diagnostics on stderr only: command stdout and
Podman output are not filtered, errors are always shown, and image-package
secret warnings remain unconditional.

Configure env vars: `KLEPKG_<LOCAL>__<ARG>` or `KLEPKG_<ARG>`, uppercased with
non-alphanumeric characters converted to `_`.
