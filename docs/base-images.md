# Build environments and base images

A build environment supplies the execution platform, recipe family, and builder
base image. A base image is either an external pinned image (`base_image`) or an
image package built by `klepkg` itself (`base`).

## External base image

```yaml
build_environments:
  alpine-amd64:
    build_platform: linux/amd64
    family: alpine
    base_image: docker.io/library/alpine:3.24
```

Recipes consume it through the reserved `BASE_IMAGE` ARG:

```dockerfile
ARG BASE_IMAGE
FROM ${BASE_IMAGE} AS build
# ...
```

The default value on `ARG BASE_IMAGE` is only a convenience for manual builds;
the tool passes the environment's authoritative value.

## Package-built base image

A package with `output_type: image` publishes an OCI archive. An environment
using `base` references that package's sole image output and the environment
that builds it:

```yaml
schema: 1
default_target: linux/amd64
build_environments:
  seed-amd64:
    build_platform: linux/amd64
    family: alpine
    base_image: docker.io/library/alpine:3.24
  app-amd64:
    build_platform: linux/amd64
    family: alpine
    base:
      package: seed-image
      source_environment: seed-amd64
repositories:
  local:
    type: local
    path: packages
    packages:
      - name: seed-image
        environments: [seed-amd64]
      - name: app
        environments: [app-amd64]
```

The producer package `packages/seed-image/INFO.yaml`:

```yaml
schema: 1
name: seed-image
version: "1.0.0"
revision: "1"
output_type: image
containerfiles:
  - file: Containerfile
    family: alpine
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
outputs:
  image:
    mode: image
    name: seed-image
    export_filename: seed-image-${KLEPKG_PACKAGE_VERSION}.oci.tar
```

`packages/seed-image/Containerfile` ends with the image rootfs:

```dockerfile
ARG BASE_IMAGE
FROM ${BASE_IMAGE} AS rootfs
RUN printf 'seed\n' > /etc/seed-marker
```

The consumer `packages/app/INFO.yaml` is a normal rootfs package:

```yaml
schema: 1
name: app
version: "1.0.0"
revision: "1"
containerfiles:
  - file: Containerfile
    family: alpine
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
outputs:
  data:
    path: /out/app.txt
    filename: app.txt
    export_filename: app-${KLEPKG_PACKAGE_VERSION}.txt
```

`packages/app/Containerfile` receives the package-built image as `BASE_IMAGE`:

```dockerfile
ARG BASE_IMAGE
FROM ${BASE_IMAGE} AS build
RUN test "$(cat /etc/seed-marker)" = seed && \
    mkdir -p /out && printf 'app\n' > /out/app.txt

FROM scratch AS artifact
COPY --from=build /out /out
```

Build:

```sh
./klepkgw build --package app
```

The `seed-image` node is an implicit prerequisite: it builds under
`seed-amd64`, its OCI archive is loaded into local Podman storage, and `app`
receives the matching local reference in `BASE_IMAGE`.

### Rules

- `base.package` must be selected in the bundle and have `output_type: image`.
- The producer package must allow its `source_environment`.
- `source_environment.build_platform` must equal the consuming environment's
  `build_platform`.
- Image packages require `artifact_platform` to equal `build_platform`.
- Image outputs cannot be ordinary `build_dependencies`.
- The base input identity is the source node's build key. Changing the
  producer's inputs invalidates consumers even if the rebuilt image happens to
  have identical content.
- `--accept-stale-cache <producer-package>` (repeatable on `plan`, `build`, and
  `dist`) deliberately accepts an existing valid cached producer result even
  when its build key changed. Its old stamp key is preserved, so unchanged
  image consumers remain cached; a missing or damaged cached result for the
  changed key fails instead of rebuilding.
- Base chains are checked for cycles.

## Deriving one image from another

An image package can itself use a package-built base. The chain is just another
environment entry:

```yaml
build_environments:
  app-amd64:
    build_platform: linux/amd64
    family: alpine
    base:
      package: seed-image
      source_environment: seed-amd64
  derived-amd64:
    build_platform: linux/amd64
    family: alpine
    base:
      package: derived-image
      source_environment: app-amd64
```

`derived-image` is an `output_type: image` package selected with
`environments: [app-amd64]`; it builds on `app-amd64`'s base (`seed-image`) and
publishes its own image. A third package selected under `derived-amd64` then
receives `derived-image`'s rootfs as `BASE_IMAGE`. Both producer packages
(`seed-image` and `derived-image`) must be selected. A chain that loops back to
an earlier environment is rejected.

## Environment selection

The host determines which environments run natively. For each requested package
and artifact target, the executor selects the unique allowed environment whose
`build_platform` matches the host. Repositories and package selections may set
unordered `environments` allowlists; a package allowlist replaces the repository
allowlist. Multiple host-matching candidates require
`--build-environment <name>`, which must be allowed for every requested package.
Packages may build in different environments in one invocation.
