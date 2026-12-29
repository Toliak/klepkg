# Configuration

Configuration has two layers: packages declare variables in `ARG.yaml`, and the
committed `bundle-config.yaml` stores non-secret overrides and wiring.
Secrets are stored separately; see [secrets](secrets.md).

## Package arguments: `ARG.yaml`

Each selected package may declare arguments scoped as
`<local-package>/<ARG>`. The same ARG name in different packages is independent.

```yaml
schema: 1
args:
  VERSION:
    prompt: "release version"
    type: string
    default: stable
    choices:
      - name: stable
        value: "1.2.3"
      - name: next
        value: "2.0.0-rc1"
    allow_custom: true
  URL:
    prompt: "artifact URL"
    type: string
    default: "https://example.invalid/${VERSION}/artifact"
  SHA256:
    type: string
    required: true
    validate: "^[0-9a-f]{64}$"
```

- `type` is `string` (default), `secret`, `bool`, `path`, or `enum`.
- `default` is non-secret; it may reference other ARGs in the same package with
  `${NAME}`. Secret arguments must not have a default.
- `choices` maps a displayed name to a value. Choosing the name resolves to the
  value; custom strings are accepted when `allow_custom` is true (the default).
- `enum` requires non-empty `enum` and accepts only those literal values.
- `validate` is a regular expression applied to the resolved value.
- `required: true` means an empty/missing value fails validation and builds.

`INFO.yaml` `version` may reference a same-package ARG:

```yaml
version: ${VERSION}
```

Configured or default values resolve before build nodes are created. `revision`
remains literal.

## Bundle values and wiring: `bundle-config.yaml`

`bundle-config.yaml` at the bundle root holds committed non-secret values and
`${...}` wiring:

```yaml
schema: 1
values:
  RELEASE: "1.2.3"
  RELEASE_URL: "https://example.invalid/${RELEASE}/artifact"
  pinp/VERSION: "${RELEASE}"
  other/VERSION: "${RELEASE}"
```

- Keys containing `/` are package-scoped variables, e.g. `pinp/VERSION`.
- Unqualified keys are bundle-local values. They are never prompted for and are
  not passed as build ARGs.
- In bundle scope, `${NAME}` refers to a bundle-local value and
  `${package/ARG}` to a package variable. References resolve recursively with
  cycle detection.
- Explicit `bundle-config.yaml` values override package defaults.
- `bundle.yaml` fields such as `build_environments.*.base_image` may use
  non-secret `${...}` expansions, for example `base_image: ${DEBIAN_IMAGE}`.
- Secret-tainted values cannot flow into non-secret values, build-environment
  fields, build ARGs, logs, or manifests.

## Configure dialog

```sh
./klepkgw configure
./klepkgw configure --defaults
./klepkgw configure --answers answers.yaml
```

`configure` loads all selected package `ARG.yaml` definitions in a stable order,
prompts for package variables not supplied by expressions, writes non-secret
overrides to `bundle-config.yaml`, and writes secret values under
`.klepkg/secrets/<local-package>/<ARG>`. Prompt labels show
`<local-package>/<ARG>` plus the optional `prompt` text. Existing answers become
the new defaults, so re-runs are idempotent.

The answers file is a host-path YAML map using scoped keys:

```yaml
pinp/VERSION: "1.2.3"
app/TOKEN: "s3cret"
```

Environment variables are also accepted when a value is not already configured:
`KLEPKG_<LOCAL>__<ARG>` (preferred, e.g. `KLEPKG_PINP__PINP_VERSION`) or
`KLEPKG_<ARG>`. Non-alphanumeric characters become `_` and letters are
uppercased.

`configure` rewrites `bundle-config.yaml` deterministically and does not
preserve comments or hand-authored ordering/formatting. It is local: no network,
no Podman, no builds. `configure` preserves git repository credentials under
`.klepkg/secrets/_git/`; `init` does not consume `bundle-config.yaml` or package
ARG values, though it may prompt for and store repository credentials.
