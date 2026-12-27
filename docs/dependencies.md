# Dependencies

A build dependency hands another selected package's published artifacts to a
recipe. Dependencies are ordinary graph edges: the tool builds them first and
exposes their output directory as a named Podman build context.

## Declare the dependency

In the consumer's `INFO.yaml`:

```yaml
schema: 1
name: middle
version: "1.0.0"
revision: "1"
build_dependencies:
  - package: base
    outputs: [data]
containerfiles:
  - file: Containerfile
    family: alpine
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
outputs:
  data:
    path: /out/middle.txt
    filename: middle.txt
    export_filename: middle-${KLEPKG_PACKAGE_VERSION}.txt
```

- `package` is the dependency name written in `INFO.yaml`; it has no repository
  qualification.
- `outputs` selects only the artifacts needed. Omitted means all outputs.
- `allow_cross_environment: true` permits resolving the dependency in another
  allowed build environment when the consumer's environment has no compatible
  variant; default is `false`.

Every dependency must also be selected in `bundle.yaml`. Selection is exhaustive;
the tool does not add dependencies automatically.

## Consume it in the Containerfile

For dependency name `base`, the executor passes a named build context
`deps_base`, rooted at the dependency's published directory. Artifacts are files
at `<artifact>/<filename>`:

```dockerfile
ARG BASE_IMAGE
FROM ${BASE_IMAGE} AS build
COPY --from=deps_base data/data.txt /incoming-base.txt
RUN test "$(cat /incoming-base.txt)" = "base" && \
    mkdir -p /out && printf 'middle\n' > /out/middle.txt

FROM scratch AS artifact
COPY --from=build /out /out
```

`RUN --mount=from=deps_base,...` works as well. The tool does not copy or
extract dependency trees; a recipe that wants to unpack an archive does so
inside its own Containerfile.

## Complete chain

Bundle selection:

```yaml
repositories:
  local:
    type: local
    path: packages
    environments: [alpine-amd64]
    packages:
      - name: base
      - name: middle
      - name: app
```

- `base` declares output `data` at `/out/data.txt`, filename `data.txt`.
- `middle` declares `build_dependencies: [{package: base, outputs: [data]}]` and
  copies `deps_base` `data/data.txt`.
- `app` declares `build_dependencies: [{package: middle, outputs: [data]}]` and
  copies `deps_middle` `data/middle.txt`.

Build the leaf:

```sh
./klepkgw plan --package app
./klepkgw build --package app
```

The plan includes `base`, `middle`, and `app` in dependency order.

## Renaming across bundles and repositories

`local_name` renames a selected package in the bundle namespace.
`rename_dependencies` maps a dependency name written in `INFO.yaml` to a final
local package name, one step with no chaining. Package-level rules override
repository-level rules.

```yaml
repositories:
  extra:
    type: local
    path: extra
    rename_dependencies:
      middle: extra-middle
    packages:
      - name: middle
        local_name: extra-middle
      - name: aliasapp
        path: github/aliasapp
        local_name: aliased-app
```

If `aliasapp` has `build_dependencies: [{package: middle}]`, the bundle resolves
it to local package `extra-middle`, but the Containerfile still uses
`--from=deps_middle`: the context alias is always based on the dependency name
written in `INFO.yaml`.

## Resolution rules

- A dependency keeps the consumer's artifact target and build platform.
- Resolution prefers the consumer's exact build environment variant.
- Another allowed environment is used only when the dependency declares
  `allow_cross_environment: true` and exactly one compatible candidate exists.
- Incompatible dependencies, missing dependencies, cycles, and image outputs
  used as ordinary dependencies are errors.
- Changing a dependency's selected artifact bytes invalidates the consumer;
  touching a recipe without changing selected outputs does not.
