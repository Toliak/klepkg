# klepkg TODO

Status: initial implementation complete, including bundle-local package naming, repository-relative package paths, artifact-only rootfs builds, image outputs, package-built base images, cross-compiled artifact targets with reusable build environments, package/repository environment allowlists, cross-environment dependency opt-in, mixed-environment generation, explicit Containerfile selectors, explicit single-file rootfs outputs with reserved target-variable placeholders, recipe-created archives, all-packages builds, and the generated Makefile/helper refactor. Shared decisions/deferrals remain in `docs/design.md` §16; implementation details are summarized in §17.

Settled decisions:

- Implementation language is **Go**, released as a static binary (`CGO_ENABLED=0`) for `linux/amd64` and `linux/arm64`.
- The tool is distributed as an architecture-specific static binary verified by SHA-256; see `../kle-oss-bundle/TODO.md` for the bootstrap contract.
- CLI surface: `init`, `configure`, `check`, `generate`, `schema [bundle|info|arg|bundle-config]` (`--version` and `--help` included).
- Shared decisions and deferrals collected from the three TODOs are recorded in `docs/design.md` §16; this file lists tool-specific tasks only.

## Go conventions (mandatory)

- **Do not use raw pointers to express optional values.** Go has no compile-time null-safety.
- Provide a generic `Optional[T]` wrapper (`Some`, `None`, `IsPresent`, `Value`, `OrElse`, `Map`) in `internal/optional` and use it for every optional field, argument, and return value.
- A pointer that may be `nil` is allowed **only inside constructors**, while an object is being assembled.
- Anywhere else — stored in a struct field, passed as a parameter, returned from a function, or kept in a collection — a pointer must be non-nil. Document and assert that invariant; prefer values or `Optional[T]` over pointers.
- Add review checks, and where practical tests or a linter, to catch nil-able pointers escaping constructors.

## Foundation

- [x] Add `go.mod` with a pinned Go version and toolchain.
- [x] Establish layout: `cmd/klepkg/`, `internal/...`, `internal/optional/`.
- [x] Select a pure-Go YAML library with strict decoding (`KnownFields`-style) and line/column diagnostics; avoid cgo dependencies.
- [x] Implement CLI subcommands, consistent diagnostics, exit codes, and `--version` via `-ldflags -X`.
- [x] Implement `Optional[T]` and its tests.
- [x] Define the domain model: `Target`, `Repository`, `Package`, `Output`/`Artifact`, `ArgSpec`, `Bundle`, `BuildNode`, `ResolvedGraph`.
- [x] Keep canonical source identity `repository:package`; assign unique bundle-local package names with repository/package dependency rename rules and no repository references in package `INFO.yaml`.
- [x] Implement safe name and path validation (no escaping bundle/context directories).
- [x] Document lint/format/test commands (at minimum `go vet ./...`, `go test ./...`).

## Schemas

- [x] Define versioned schemas for `bundle.yaml` (with `build_environments` and `repositories` sections), `bundle-config.yaml`, `repositories.lock`, `INFO.yaml`, and `ARG.yaml`.
- [x] Reject malformed YAML, duplicate keys, unknown fields, and unsupported schema versions.
- [x] Produce errors that identify the file and, where possible, YAML location and package/target.
- [x] Add golden fixtures for valid and invalid inputs.
- [x] Make the embedded `bundle.schema.json`, `info.schema.json`, `arg.schema.json`, and `bundle-config.schema.json` the structural source of truth at runtime and expose them with `klepkg schema [bundle|info|arg|bundle-config]`.

## Loading and resolution (shared by `check` and `generate`)

- [x] Implement one loader/resolver used by both commands; no duplicate validation paths.
- [x] Load local `packages/` and external repository descriptions.
- [x] Allow package selections to name a repository-relative `path` (defaulting to `name`) so packages may be organized in safe subdirectories without changing package names.
- [x] Treat build-environment configuration as authoritative for `BASE_IMAGE` and build platform; derive one target per artifact platform; reserve `BASE_IMAGE` and `KLEPKG_*` so package ARGs cannot conflict.
- [x] Define ARG precedence between targets, bundle config, and `ARG.yaml`.
- [x] Resolve explicit Containerfile selectors over `(family, artifact_platform, build_platform)` with tuple-collision errors and `overlay/`.
- [x] Resolve package `output_type` (`rootfs`/`image`) and package-built base images built from a package's sole image output under a `source_environment`.
- [x] Reject incompatible dependencies, incompatible base packages, target base cycles, and image outputs selected as build dependencies.
- [x] Validate output declarations: unique names, valid in-container paths, file or directory.
- [x] Validate dependency artifact selections against the referenced package's outputs.
- [x] Support unordered repository/package `environments` allowlists with package replacement and validate base-image source-environment membership.
- [x] Expand build nodes per package/target/build-environment variant; dependencies prefer the same environment and allow another allowed environment only when `allow_cross_environment: true`.
- [x] Detect missing packages, cycles, ambiguous names, cross-target dependencies, and output collisions.
- [x] Resolve configured values when loading `bundle.yaml`, so a target can reference a configured base image; secret-typed variables are excluded from expansion.
- [x] Produce a deterministic resolved build plan.

## Commands

- [x] `init`: the bundle wrapper `klepkgw` lazily downloads/verifies `.klepkg/tool/klepkg` (pinned SHA-256 in `klepkgw.conf`) and invokes it directly on the host — no bootstrap container or root Makefile. `klepkg init` owns repository materialization and lock creation using pure-Go go-git v6 (no Git CLI), supporting both SHA-1 and SHA-256 repositories. Configuration is a separate explicit step; `init` is the only `klepkg` command that may materialize repositories over the network, while wrapper tool acquisition is lazy for all `klepkg:*` commands (§16, items 1-2).
- [x] `configure`: kickstart-like dialog, offline and Podman-free; see "Configure".
- [x] `check`: read-only, offline, no Podman, no writes.
- [x] `generate`: run exactly the same validation, then emit the Makefile and build helper; offline, no Podman, no Make, no builds.
- [x] `schema [bundle|info|arg|bundle-config]`: print an embedded JSON Schema to stdout without reading bundle state.
- [x] Support bundle composition via optional `bundles:` entries with explicit local/git child bundles and explicit package/environment imports (`name` + optional `local_name`), recursive `init`/lock/workspace materialization, flattened resolver remapping, inherited namespaced config defaults with parent overrides, cycle/collision/unresolved-reference errors, and offline initialized loading.
- [x] Use temporary files plus atomic renames; a failed `generate` must leave the previous valid Makefile untouched.

## Wrapper

- [x] Provide the canonical wrapper source at `wrapper/klepkgw`; bundles carry a self-contained copy and shell-compatible `klepkgw.conf`. No `klepkg` command installs or updates the wrapper.
- [x] Dispatch generic `klepkg:*` pass-through commands with lazy acquisition of `.klepkg/tool/klepkg`; prefer `curl`, fall back to `wget`, verify downloads against pinned SHA-256 before execution, install atomically, and re-copy environment-supplied `KLEPKG_FILE` development binaries without checksum verification; a `KLEPKG_FILE` set only in `klepkgw.conf` is ignored.
- [x] Dispatch `bundle:build` through `.klepkg/generated/Makefile` and `bundle:clean` through the generated helper plus `.klepkg/generated/` removal, without acquiring or requiring the tool or YAML parsing.
- [x] Add wrapper tests in `test/e2e/test_klepkgw.py`; keep no wrapper test files in bundles.

## Configure

Package `ARG.yaml` files own variable definitions (scoped as `<local-package>/<ARG>`); `bundle-config.yaml` stores committed non-secret values, wiring, and `${...}` references; see `docs/design.md` section 12.

- [x] Extend package `ARG.yaml` definitions with `prompt`, `type` (`string`, `secret`, `bool`, `path`, `enum`), `default`, `required`, `validate`, `enum`, named `choices`, and `allow_custom`.
- [x] Implement `klepkg configure` as an ordered, kickstart-like prompt sequence with defaults from existing answers.
- [x] Support `--defaults`, `--answers FILE`, and environment-supplied non-interactive/CI input.
- [x] Validate types, required values, enums, regexes, and paths; errors identify the variable and file.
- [x] Never echo or log secret values; mask them in any output.
- [x] Write resolved non-secret overrides atomically to committed root `bundle-config.yaml`; preserve bundle-local/derived and `${...}` wiring entries (rewrites drop comments/formatting, documented in `docs/configuration.md`).
- [x] Write secrets separately as restrictive-permission per-secret files under `.klepkg/secrets/<local-package>/<ARG>`; never place them in generated Makefiles, manifests, ARG values, logs, or committed files.
- [x] Make re-runs idempotent; have `check` verify that every required variable has a valid resolved value.
- [x] Keep `configure` local: no network, no Podman, no builds.
- [x] Resolve package-scoped values and pass non-secret values as build ARGs; stage secret-typed values into the `klepkg_secrets` named build context for read-only bind mounts, with cache-aware bind-mount checksums and unconditional warnings for image outputs (`docs/design.md` §16, item 5).

## Makefile generation

- [x] Define deterministic, target/package-scoped build, artifact, stamp, and manifest path conventions, including an explicit raw/passthrough case (`docs/design.md` §16, item 7).
- [x] Generate one build node per package/target/variant, with one stamp per node; all outputs belong to that node.
- [x] Pass dependency package outputs as named Podman build contexts `deps_<dependency-name>=out/<target>/<local-package>/`; dependents consume published artifact files directly without host staging or extraction (§7, §16, items 11, 13-14).
- [x] Generate compact per-node Makefile invocations and a deterministic generated shell helper; rootfs builds use artifact-only final Containerfile stages with local Podman `--build-context`, `--output type=local,dest=...`, `--build-arg BASE_IMAGE=...`, and target platform; image builds publish an OCI archive and consuming nodes load it for `BASE_IMAGE`.
- [x] Select environments per package/target from allowlists and the host platform, supporting mixed-environment invocation and explicit allowed `BUILD_ENVIRONMENT` overrides.
- [x] Support optional `PACKAGE` (all packages for `TARGET`), `TARGET=all`, and `PACKAGE=<name> TARGET=all` via generated stamp selection with explicit unknown-selection errors.
- [x] Automatically load/tag selected `output_type: image` archives into local Podman as `<oci_export.prefix><output.name>:<version>` when bundle `oci_export.enabled` is true, including no-op rebuilds and duplicate-reference validation.
- [x] Generate flattened `<paths.build>/<target-slug>/<build-environment>/<local-package>/` and matching `<paths.out>/` paths, with optional safe `bundle.yaml` `paths.build`/`paths.out` roots (defaults `build`/`out`), byte-identical file copies for explicit Containerfile-produced outputs, expanded target-variable placeholders, hashes, manifests with source/platform provenance, and atomic publication; no host archiving or successful stamp/partial output on failure.
- [x] Add rebuild dependencies on recipes, overlays, Containerfiles, targets, ARG values, and dependency artifacts.
- [x] Keep it non-recursive, deterministic, inspectable, and executable with `make -j`.
- [x] Ensure the result parses no YAML and invokes neither `klepkg` nor Git.
- [x] Move fixed tool, secret, repository, and generated state under the ignored `.klepkg/` root; keep configurable build/out roots in `bundle.yaml` and expose helper-backed `clean` for them.

## Tests and CI

Testing philosophy (pinned):

- **Prefer one e2e test over ten unit tests.** Do not create a lot of narrow, duplicative tests; the end-to-end fixture is the backbone of verification.
- Happy-path behaviour belongs in the e2e fixture, not in a pile of unit tests.
- **If a unit test is created, it must check bad behaviour**: invalid schemas, malformed input, cycles, missing outputs, failed generation, bad diagnostics, nil-able pointer misuse, and other error/failure paths.

- [x] Build one e2e fixture `base` / `middle` / `app` with two target Containerfiles, owned by `klepkg` tests only, including a package stored in a repository subdirectory.
- [x] In that fixture cover multiple artifacts from one package, artifact selection by dependents (including Containerfile-created archive files and path/filename placeholders), cross-repository bundle-local renaming and context aliases, family/platform compatibility, package-built base images, mixed-environment and cross-environment dependency builds, all-packages/TARGET=all builds, no-op rebuilds, leaf/dependency/target-specific changes, failed-build cleanup, and running the generated Makefile/helper without `klepkg`.
- [x] Cover missing outputs and dependency cycles with Go resolver unit tests, not the e2e fixture.
- [x] Cover bundle selection boundaries: undefined repositories, missing lock entries, absent selected packages, ignored unselected packages, non-automatic dependency selection, and empty selection.
- [x] Run the e2e fixture as a black-box pytest suite against the prebuilt static binary (`test/e2e`, Python 3.13 + uv + Ruff).
- [x] Add only a small number of negative unit tests for schemas, resolver, `Optional[T]`, `configure`, and Makefile determinism, limited to invalid input and failure paths.
- [x] Verify secrets never appear in generated files, logs, or manifests.
- [x] CI: `go vet`, `go test`, cross-builds for `amd64` and `arm64`, static-binary verification, `SHA256SUMS` generation, Ruff lint/format, and the pytest e2e suite.

## Documentation

- [x] Update `klepkg/README.md` and `klepkg/docs/` with purpose, CLI, workflow, format, configuration, wrapper, and development documentation.
- [x] Document release/versioning and static-build commands.

## Open decisions

None. Shared decisions and deferrals are recorded in `docs/design.md` §16; tool-specific implementation tasks above still stand.
