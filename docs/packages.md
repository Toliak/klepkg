# Packages

A package is a directory containing `INFO.yaml`, an optional `ARG.yaml`, one or
more explicitly selected Containerfiles, and an optional `overlay/` build
context.

```text
packages/hello/
  INFO.yaml
  ARG.yaml          # optional
  Containerfile
  overlay/          # optional build context; copied as-is by Podman
```

## `INFO.yaml`

```yaml
schema: 1
name: app
version: ${APP_VERSION}
revision: "1"
build_dependencies:
  - package: middle
    outputs: [data]
containerfiles:
  - file: Containerfile
    family: alpine
    artifact_platforms: [linux/amd64, linux/arm64]
    build_platforms: [linux/amd64]
outputs:
  data:
    path: /out/${KLEPKG_ARTIFACT_ARCH}/app.txt
    filename: app-${KLEPKG_ARTIFACT_ARCH}.txt
    export_filename: app-${KLEPKG_PACKAGE_VERSION}-${KLEPKG_ARTIFACT_ARCH}.txt
```

- `name` must match the bundle selection `name`.
- `version` may reference a same-package ARG (`version: ${APP_VERSION}`, with
  `APP_VERSION` defined in the package's `ARG.yaml`); configured values resolve
  before build nodes are created. `revision` is a literal.
- `containerfiles` is required and explicit. Each selector pairs a recipe file
  with its `family`, supported `artifact_platforms`, and supported
  `build_platforms`. Overlapping entries for the same tuple are rejected.
- `build_dependencies` declares package dependencies; see
  [dependencies](dependencies.md).
- `outputs` declares named, single-file artifacts for rootfs packages, or the
  sole image output for image packages.

## Rootfs packages

`output_type` defaults to `rootfs`. Builds use Podman `--output type=local`, so
the final Containerfile stage must be artifact-only and contain only the files
declared in `outputs`:

```dockerfile
ARG BASE_IMAGE
FROM ${BASE_IMAGE} AS build
RUN mkdir -p /out && printf 'hello\n' > /out/hello.txt

FROM scratch AS artifact
COPY --from=build /out /out
```

Declared outputs must exist as regular files after the build. A missing output
fails the whole package build; the tool publishes files byte-identically and
does not archive them. If a package needs an archive, create it inside the
Containerfile.

Output fields:

| Field | Meaning |
|---|---|
| `path` | Required absolute path inside the exported rootfs. Supports reserved platform placeholders. |
| `mode` | Must be `raw` (default) for rootfs outputs. |
| `filename` | Published basename; defaults to the basename of `path`. Supports reserved platform placeholders. Usually omit platform placeholders so dependents get a stable path. |
| `export_filename` | Flat `dist` basename; defaults to `filename`. Also supports `${KLEPKG_PACKAGE_VERSION}`. |

## Image packages

`output_type: image` produces one image output. Its final Containerfile stage is
the image rootfs, not an artifact-only stage:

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

```dockerfile
ARG BASE_IMAGE
FROM ${BASE_IMAGE} AS rootfs
RUN printf 'seed\n' > /etc/seed-marker
```

- Image packages require `artifact_platform` to equal the selected
  `build_platform`.
- `outputs` may be omitted for one implicit output named after the package.
- An explicit image output requires a literal `name`; it is used for optional
  Podman export (`oci_export`). See [distribution](distribution.md).
- Image archives are consumed as package-built base images, not as ordinary
  build dependencies. See [base images](base-images.md).

## Containerfile inputs

The build executor supplies these reserved ARGs; packages may not declare the
`KLEPKG_` prefix and `BASE_IMAGE` is also reserved:

| ARG | Value |
|---|---|
| `BASE_IMAGE` | Selected environment's builder base image or package-built image reference. |
| `KLEPKG_BUILD_PLATFORM`, `KLEPKG_BUILD_OS`, `KLEPKG_BUILD_ARCH`, `KLEPKG_BUILD_VARIANT` | Execution platform. |
| `KLEPKG_ARTIFACT_PLATFORM`, `KLEPKG_ARTIFACT_OS`, `KLEPKG_ARTIFACT_ARCH`, `KLEPKG_ARTIFACT_VARIANT` | Artifact platform. |

Use `ARG BASE_IMAGE` and `FROM ${BASE_IMAGE}`; the default value, if any, is
only for manual builds. Recipes derive output compilation from
`KLEPKG_ARTIFACT_*` and run stages on `KLEPKG_BUILD_PLATFORM`.

`overlay/` is the main build context and is passed without copying. The selected
Containerfile is passed with `-f`.

## Output placeholders

`path` and `filename` accept only reserved `KLEPKG_BUILD_*` and
`KLEPKG_ARTIFACT_*` placeholders. `export_filename` additionally accepts
`KLEPKG_PACKAGE_VERSION`. Placeholder values expand per node.
