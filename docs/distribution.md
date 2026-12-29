# Distribution and OCI export

`dist` builds the selected targets and publishes flat versioned files into
`paths.dist` (default `dist/`). `oci_export` optionally loads selected image
packages into local Podman storage under a stable tag during `dist`; `build`
does not export OCI images.

## Multi-target dist

Suppose `tool` supports both artifact platforms from one `linux/amd64` build
environment (cross-compiling inside the Containerfile):

```yaml
schema: 1
default_target: linux/amd64
build_environments:
  alpine-amd64:
    build_platform: linux/amd64
    family: alpine
    base_image: docker.io/library/alpine:3.24
repositories:
  local:
    type: local
    path: packages
    environments: [alpine-amd64]
    packages:
      - name: tool
```

`packages/tool/INFO.yaml`:

```yaml
schema: 1
name: tool
version: "1.0.0"
revision: "1"
containerfiles:
  - file: Containerfile
    family: alpine
    artifact_platforms: [linux/amd64, linux/arm64]
    build_platforms: [linux/amd64]
outputs:
  data:
    path: /out/tool.txt
    filename: tool.txt
    export_filename: tool-${KLEPKG_PACKAGE_VERSION}-${KLEPKG_ARTIFACT_ARCH}.txt
```

```dockerfile
ARG BASE_IMAGE
FROM ${BASE_IMAGE} AS build
ARG KLEPKG_ARTIFACT_ARCH
RUN mkdir -p /out && printf '%s\n' "${KLEPKG_ARTIFACT_ARCH}" > /out/tool.txt

FROM scratch AS artifact
COPY --from=build /out /out
```

Run both targets:

```sh
./klepkgw dist --target all
```

Result:

```text
dist/tool-1.0.0-amd64.txt
dist/tool-1.0.0-arm64.txt
```

- `dist` accepts `--target <platform|all>` (default `default_target`) and
  `--build-environment`, but no `--package`.
- It builds, loads/tags selected image packages when `oci_export` is enabled,
  and atomically replaces `paths.dist/`.
- Flat export names come from each output's `export_filename`, defaulting to
  `filename`. Names must be unique among nodes selected together, so multi-target
  packages normally include `${KLEPKG_ARTIFACT_ARCH}` or another platform
  placeholder.
- `filename` is the stable published name used by dependents; keep platform
  placeholders out of it when consumers should find a fixed path.

## OCI export

Enable automatic loading/tagging of selected image packages in `bundle.yaml`:

```yaml
oci_export:
  enabled: true
  prefix: "localhost/"
```

An image output with `name: seed-image` and resolved package version `1.0.0` is
loaded into local Podman storage and tagged exactly as:

```text
localhost/seed-image:1.0.0
```

The tag is `<prefix><name>:<version>`: the prefix is concatenated literally with
no inserted `/`; there is no `latest` tag or platform suffix. `prefix` is
required and non-empty when enabled, and the final reference must be a valid OCI
repository name and tag. Duplicate references among nodes selectable together
are rejected during `check` and `plan`.

Export is a `klepkg dist` phase (not a `klepkg build` phase): it also runs on
no-op dist rebuilds using the published archive. If only the Podman load/tag
step fails, the previous `paths.dist/` contents and successful package stamps
are preserved. `klepkg clean` does not remove final images exported to Podman
storage.

An image output's archive is published as `<output-key>.oci.tar` unless
`export_filename` overrides it; flat export only renames the archive and does not
change its embedded OCI tag.
