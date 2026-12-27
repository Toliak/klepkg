# Bundle

`bundle.yaml` is the single declarative file for a bundle. It selects packages
from local or git repositories, defines reusable build environments, and sets
the default artifact target.

## Complete example

```yaml
schema: 1
default_target: linux/amd64

paths:
  build: build
  out: out
  dist: dist

build_environments:
  debian-amd64:
    build_platform: linux/amd64
    family: debian
    base_image: docker.io/library/debian@sha256:<amd64-digest>
  debian-arm64:
    build_platform: linux/arm64
    family: debian
    base_image: docker.io/library/debian@sha256:<arm64-digest>

repositories:
  packages:
    type: local
    path: packages
    environments: [debian-amd64, debian-arm64]
    rename_dependencies:
      old-tool: tool
    packages:
      - name: tool
        path: tooling/tool
        local_name: tool
      - name: app
        environments: [debian-amd64]

oci_export:
  enabled: true
  prefix: "localhost/"
```

## Package selections

Package selections are the complete list of packages in the plan. Dependencies
are not selected automatically: every package needed by a build, including
transitive dependencies, must be listed. Packages present in a repository but
not listed are ignored.

| Field | Meaning |
|---|---|
| `name` | Package identifier; must match the package's `INFO.yaml` `name`. |
| `path` | Repository-relative package directory; defaults to `name`. Use it for packages in subdirectories. |
| `local_name` | Bundle-local package name; defaults to `name`. Must be unique across the bundle. |
| `environments` | Allowed build environments for this package; replaces the repository allowlist. |
| `rename_dependencies` | Maps dependency names written in `INFO.yaml` to bundle-local package names; package rules override repository rules. |

A dependency rename changes which local package owns the name, not the
Containerfile alias: the consumer still uses `deps_<INFO-name>`. See
[dependencies](dependencies.md).

## Repositories

`type: local` uses `path` relative to the bundle root. `type: git` uses `url`
and an optional `ref`; `repositories.lock` pins the resolved revision. `init`
materializes external repositories under `.klepkg/repos/`.

`environments` at repository level is the default allowlist for its packages.
Omitted at both repository and package level, any compatible build environment
is allowed.

## Targets

A target is an artifact platform such as `linux/amd64` or `linux/arm64`. Targets
are derived from the explicit `containerfiles` selectors in selected packages;
there is one target per artifact platform. `default_target` must name a derived
target. `--target all` selects every derived target.

## Build environments

Each environment sets `build_platform`, `family`, and exactly one of:

- `base_image` — a pinned builder image reference;
- `base` — a selected package's sole image output built under a
  `source_environment` with the same build platform.

See [base images](base-images.md) for package-built bases and environment
selection.

## Paths and output directories

`paths.build`, `paths.out`, and `paths.dist` are optional bundle-relative roots
and default to `build`, `out`, and `dist`. They must be distinct, non-overlapping,
stay inside the bundle, and not overlap `.klepkg` or bundle inputs. Child bundle
paths are ignored.

Published files live at
`<out>/<target-slug>/<build-environment>/<local-package>/<artifact>/<filename>`.

## Composing child bundles

A bundle can import explicit packages and environments from child bundles:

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

Only listed packages and environments are imported. Imported package
dependencies must also be imported, and imported environment `base` references
must map to imported packages and environments. Name collisions, duplicate
imports, and composition cycles are errors.

Child non-secret configuration values relevant to imported packages and
environments are inherited as defaults: child bundle-local values become
`<bundle-alias>.<VALUE>`, and child package values use the parent-local package
name. The top-level `bundle-config.yaml` overrides them. Child secrets, wrapper
files, paths, locks, and default targets are ignored; `init` recursively
materializes child bundles and repositories into the top-level lock.
