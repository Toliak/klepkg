# Configuration

`bundle.yaml` declares the bundle structure in a single file: selected packages
nested under `repositories` (with optional local names and dependency rename
rules and optional allowlisted build environments), reusable
`build_environments` (`build_platform`, `family`, and either a pinned base image
or a package-built base image referencing its sole image output and
`source_environment`), and `default_target`. Targets are artifact platforms
derived from package `containerfiles` selectors, one target per artifact
platform. Optional `oci_export` controls automatic local Podman export of image
packages:

```yaml
oci_export:
  enabled: true
  prefix: "localhost/"
```

When enabled, a built image output with `name: my-image` and resolved package
version `1.2.3` is loaded into local Podman storage and tagged exactly as
`<prefix><name>:<version>` — for example `localhost/my-image:1.2.3`. The prefix
is concatenated literally with no inserted `/`; there is no `latest` tag and no
platform suffix. `prefix` is required and non-empty when enabled, and the final
reference must be a valid OCI repository name and tag.

Variable definitions live in each selected package's `ARG.yaml` and are scoped
as `<local-package>/<ARG>`. No secret value belongs in committed files.
Embedded JSON Schemas for `ARG.yaml` and `bundle-config.yaml` can be printed
outside a bundle for editor tooling:

```sh
./klepkgw klepkg:schema arg > arg.schema.json
./klepkgw klepkg:schema bundle-config > bundle-config.schema.json
```

## Package arguments

Package arguments are declared in each package's `ARG.yaml` and are
package-scoped (`<local-package>/<ARG>`); the same ARG name in different
packages is independent. Definitions support `prompt`, `type` (`string`,
`secret`, `bool`, `path`, `enum`), `default`, `required`, `validate`, `enum`,
`choices`, and `allow_custom`:

```yaml
schema: 1
args:
  VERSION:
    type: string
    default: stable
    choices:
      - name: stable
        value: "1.2.3"
      - name: next
        value: "2.0.0-rc1"
    allow_custom: true
  URL:
    type: string
    default: "https://example.invalid/${VERSION}/artifact"
```

Choosing a choice name resolves to its `value`; custom strings are accepted
when `allow_custom` is true (the default). Enums remain strict literal lists.
Package defaults may reference other ARGs in the same package with `${NAME}`.
`INFO.yaml` `version` may also reference a same-package ARG (`version:
${VERSION}`), so a configured or default version value drives both the build
ARG and resolved package metadata; `revision` remains literal in `INFO.yaml`.

## Bundle values and wiring

Non-secret values, overrides, and `${...}` wiring live in the committed
`bundle-config.yaml` at the bundle root. Child bundles composed into the parent
contribute non-secret values relevant to their imported packages and
environments as namespaced inherited defaults: child bundle-local values appear
as `<bundle-alias>.<VALUE>` and child package values map to the parent's
imported local package name. References in inherited expressions are remapped
accordingly. The parent `bundle-config.yaml` overrides inherited values; child
secret stores are never read.


```yaml
schema: 1
values:
  RELEASE: "1.2.3"
  RELEASE_URL: "https://example.invalid/${RELEASE}/artifact"
  pinp/VERSION: "${RELEASE}"
  other/VERSION: "${RELEASE}"
```

Keys containing `/` are package-scoped variables; unqualified keys are
bundle-local values (never prompted and not auto-passed as build ARGs). In
bundle scope `${NAME}` refers to a bundle-local value and `${package/ARG}` to a
package variable. References resolve recursively with cycle detection, and
secret-tainted values may not leak into non-secret values, build-environment
fields, build ARGs, generated files, logs, or manifests. Explicit values in
`bundle-config.yaml` override package defaults; keys like `pinp/PINP_VERSION`
override package defaults, while unqualified keys are bundle-local values.
`bundle.yaml` build environments may also use `${...}` expansions.
`klepkg configure` rewrites `bundle-config.yaml` deterministically and does not
preserve comments or hand-authored formatting.

## Configure dialog

`./klepkgw klepkg:configure` runs `klepkg configure` directly on the host. It
loads package `ARG.yaml` definitions, prompts for package variables not
supplied by expressions, updates non-secret values in `bundle-config.yaml`, and
writes secret values to `.klepkg/secrets/<local-package>/<ARG>` files. Each
interactive prompt displays the scoped `<local-package>/<ARG>` path together with
its `prompt` description, or the path alone when no description is set, so
parameters can be attributed to their package. It preserves
bundle-local and `${...}` wiring entries, but rewrites `bundle-config.yaml`
deterministically: hand-authored comments and formatting are not preserved.
Re-runs are idempotent and use existing answers as defaults.

Configuration values are collected only by `./klepkgw klepkg:configure`;
`./klepkgw klepkg:init` does not consume them.

For non-interactive use, pass `--defaults` or an answers file:

```sh
./klepkgw klepkg:configure --answers answers.yaml
```

The answers file must be a host path readable by the `klepkg` process and uses
scoped keys such as `pinp/PINP_VERSION`. Environment variables named
`KLEPKG_<LOCAL>__<ARG>` (for example `KLEPKG_PINP__PINP_VERSION`), or
`KLEPKG_<ARG>`, supply a value when the dialog would otherwise prompt and the
variable is not already configured.

## Secrets

Secret values are stored one file per secret at
`.klepkg/secrets/<local-package>/<ARG>` with `0600` file permissions and `0700`
directories under the ignored `.klepkg/` state directory. Each file contains the exact
secret bytes, without trimming. `configure` writes and reconciles these files
atomically; an external mechanism may also populate them at runtime. Secrets
are never stored in `bundle-config.yaml`.

Package arguments whose type is `secret` are not passed as build ARGs. The
generated helper stages them into a named `klepkg_secrets` build context and
recipes consume them with a read-only bind mount:

```dockerfile
RUN --mount=type=bind,from=klepkg_secrets,source=TOKEN,target=/run/secrets/TOKEN,ro \
    tool --token-file /run/secrets/TOKEN ...
```

The mount id is the package-local ARG name; the bundle-local name and secret
path never need to appear in the package recipe. Optional unset secrets are
exposed as empty files in the staged context; missing required secrets fail
validation and builds.

Podman/Buildah includes bind-mount source checksums in `RUN` cache keys, so
changing a secret invalidates only the secret-using `RUN` and downstream layers
while earlier layers stay cached; no `--no-cache` is required. Secret content
checksums may appear in local intermediate cache metadata.

Image-output packages that declare secrets emit an unconditional warning during
`check`/`generate` and when built. The tool cannot verify that a multi-stage
recipe's final image rootfs is free of secret material, so it does not attempt
to restrict or suppress the warning.

Secret values are never written into ARG values, generated Makefiles, build
manifests, logs, or other committed files. `configure` is local: no network
access, no Podman, no builds.
