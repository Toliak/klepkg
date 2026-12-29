# Quick start

Build one package from an empty bundle. The example assumes a bundle directory
with the wrapper already checked in (`klepkgw` and `klepkgw.conf`).

## Files

```text
my-bundle/
  bundle.yaml
  bundle-config.yaml
  klepkgw
  klepkgw.conf
  packages/
    hello/
      INFO.yaml
      Containerfile
```

`bundle.yaml`:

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
      - name: hello
```

`bundle-config.yaml`:

```yaml
schema: 1
values: {}
```

`packages/hello/INFO.yaml`:

```yaml
schema: 1
name: hello
version: "1.0.0"
revision: "1"
containerfiles:
  - file: Containerfile
    family: alpine
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
outputs:
  data:
    path: /out/hello.txt
    filename: hello.txt
    export_filename: hello-${KLEPKG_PACKAGE_VERSION}-${KLEPKG_ARTIFACT_ARCH}.txt
```

`packages/hello/Containerfile`:

```dockerfile
ARG BASE_IMAGE
FROM ${BASE_IMAGE} AS build
RUN mkdir -p /out && printf 'hello\n' > /out/hello.txt

FROM scratch AS artifact
COPY --from=build /out /out
```

## Build it

```sh
./klepkgw configure --defaults
./klepkgw check
./klepkgw plan
./klepkgw build
./klepkgw dist --target all
```

- `configure --defaults` fills package defaults into `bundle-config.yaml`.
- `check` validates offline and needs no Podman.
- `plan` prints the selected nodes and intended Podman operations; `--graph <file.svg>` also writes the selected dependency and target-artifact graph as SVG.
- `build` publishes `out/linux-amd64/alpine-amd64/hello/hello.txt`.
- `dist` writes the flat export `dist/hello-1.0.0-amd64.txt`.

For external repositories, run `./klepkgw init` before `check`. See
[workflow](workflow.md) for the full lifecycle.
