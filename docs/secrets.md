# Secrets

Secrets are package arguments with `type: secret`. They are stored as separate
files under `.klepkg/secrets/`, never passed as build ARGs, and mounted read-only
into the Containerfile from the `klepkg_secrets` build context.

## Declare the secret

`packages/app/ARG.yaml`:

```yaml
schema: 1
args:
  TOKEN:
    prompt: "registry token"
    type: secret
    required: true
  OPTIONAL_TOKEN:
    type: secret
    required: false
```

A secret's `default` must be empty. Required secrets missing from the store fail
validation and builds; optional unset secrets are staged as empty files.

## Provide the value

Interactive:

```sh
./klepkgw configure
```

Non-interactive with an answers file (host path, keys are
`<local-package>/<ARG>`):

```sh
./klepkgw configure --answers answers.yaml
```

```yaml
app/TOKEN: "s3cret"
```

Or via environment with defaults mode:

```sh
KLEPKG_APP__TOKEN="s3cret" ./klepkgw configure --defaults
```

Secret values are written to `.klepkg/secrets/app/TOKEN` with `0600` files and
`0700` directories under the ignored `.klepkg/` root. An external mechanism may
populate the same files at runtime; the tool uses the exact file bytes without
trimming. Secrets must never appear in `bundle-config.yaml`; configured secret
values cannot flow into non-secret values, environment fields, ARGs, logs, or
manifests.

## Mount it in the Containerfile

```dockerfile
ARG BASE_IMAGE
FROM ${BASE_IMAGE} AS build
RUN --mount=type=bind,from=klepkg_secrets,source=TOKEN,target=/run/secrets/TOKEN,ro \
    test -s /run/secrets/TOKEN && \
    tool --token-file /run/secrets/TOKEN

FROM scratch AS artifact
COPY --from=build /out /out
```

- `from=klepkg_secrets` selects the staged secret context.
- `source` is the package-local ARG name (`TOKEN`). The bundle-local package
  name and the `.klepkg/secrets/` path never appear in the recipe.
- The mount is read-only. Never declare the secret as an ordinary `ARG` or pass
  it as `--build-arg`.

Changing a secret file changes the node build key, and Podman includes bind
mount source checksums in `RUN` cache keys, so only the secret-using `RUN` and
downstream layers invalidate; no `--no-cache` is needed. Secret content
checksums may appear in local intermediate cache metadata.

## Image packages

An `output_type: image` package that declares secrets emits an unconditional
warning during `check`, `plan`, and builds. The tool cannot verify that a
multi-stage recipe's final image rootfs is free of secret material.
