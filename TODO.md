# klepkg TODO

Status: design and initial implementation. See `../DETAILS.md` for the design baseline and settled/deferred decisions (§16), and `../AGENTS.md` for workspace rules.

Settled decisions:

- Implementation language is **Go**, released as a static binary (`CGO_ENABLED=0`) for `linux/amd64` and `linux/arm64`.
- The tool is distributed as an architecture-specific static-binary archive verified by SHA-256; see `../kle-oss-bundle/TODO.md` for the bootstrap contract.
- CLI surface: `init`, `configure`, `check`, `generate` (`--version` and `--help` included).
- Shared decisions and deferrals collected from the three TODOs are recorded in `../DETAILS.md` §16; this file lists tool-specific tasks only.

## Go conventions (mandatory)

- **Do not use raw pointers to express optional values.** Go has no compile-time null-safety.
- Provide a generic `Optional[T]` wrapper (`Some`, `None`, `IsPresent`, `Value`, `OrElse`, `Map`) in `internal/optional` and use it for every optional field, argument, and return value.
- A pointer that may be `nil` is allowed **only inside constructors**, while an object is being assembled.
- Anywhere else — stored in a struct field, passed as a parameter, returned from a function, or kept in a collection — a pointer must be non-nil. Document and assert that invariant; prefer values or `Optional[T]` over pointers.
- Add review checks, and where practical tests or a linter, to catch nil-able pointers escaping constructors.

## Foundation

- [ ] Add `go.mod` with a pinned Go version and toolchain.
- [ ] Establish layout: `cmd/klepkg/`, `internal/...`, `internal/optional/`.
- [ ] Select a pure-Go YAML library with strict decoding (`KnownFields`-style) and line/column diagnostics; avoid cgo dependencies.
- [ ] Implement CLI subcommands, consistent diagnostics, exit codes, and `--version` via `-ldflags -X`.
- [ ] Implement `Optional[T]` and its tests.
- [ ] Define the domain model: `Target`, `Repository`, `Package`, `Output`/`Artifact`, `ArgSpec`, `Bundle`, `BuildNode`, `ResolvedGraph`.
- [ ] Use canonical package identity `repository:package`; keep recipe-level names short but resolve unambiguously.
- [ ] Implement safe name and path validation (no escaping bundle/context directories).
- [ ] Document lint/format/test commands (at minimum `go vet ./...`, `go test ./...`).

## Schemas

- [ ] Define versioned schemas for `bundle.yaml`, `targets.yaml`, `repositories.yaml`, `repositories.lock`, `configure.yaml`, `INFO.yaml`, and `ARG.yaml`.
- [ ] Reject malformed YAML, duplicate keys, unknown fields, and unsupported schema versions.
- [ ] Produce errors that identify the file and, where possible, YAML location and package/target.
- [ ] Add golden fixtures for valid and invalid inputs.

## Loading and resolution (shared by `check` and `generate`)

- [ ] Implement one loader/resolver used by both commands; no duplicate validation paths.
- [ ] Load local `packages/` and external repository descriptions.
- [ ] Treat target configuration as authoritative for `BASE_IMAGE` and platform; reserve `BASE_IMAGE` so package ARGs cannot conflict.
- [ ] Define ARG precedence between targets, bundle config, and `ARG.yaml`.
- [ ] Resolve target-specific Containerfile selection (common file plus per-target overrides) and `overlay/`.
- [ ] Validate output declarations: unique names, valid in-container paths, file or directory.
- [ ] Validate dependency artifact selections against the referenced package's outputs.
- [ ] Expand build nodes per package/target; resolve dependencies within target scope.
- [ ] Detect missing packages, cycles, ambiguous names, cross-target dependencies, and output collisions.
- [ ] Resolve configured values when loading `targets.yaml` and `bundle.yaml`, so a target can reference a configured base image.
- [ ] Produce a deterministic resolved build plan.

## Commands

- [ ] `init`: host `make init` only starts the pinned bootstrap container; the bootstrap downloads/verifies/installs the tool, then `klepkg init` owns repository materialization and lock creation. `init` runs `configure` on demand before repository download; network access for CLI commands is limited to `init` (§16, items 1-2).
- [ ] `configure`: kickstart-like dialog, offline and Podman-free; see "Configure".
- [ ] `check`: read-only, offline, no Podman, no writes.
- [ ] `generate`: run exactly the same validation, then emit the Makefile; offline, no Podman, no Make, no builds.
- [ ] Use temporary files plus atomic renames; a failed `generate` must leave the previous valid Makefile untouched.

## Configure

`configure.yaml` — the variable definitions — is owned by the bundle; see `../DETAILS.md` section 12.

- [ ] Define the `configure.yaml` schema: `name`, `prompt`/`description`, `type` (`string`, `secret`, `bool`, `path`, `enum`), `default`, `required`, `validation`, and optional `scope`.
- [ ] Implement `klepkg configure` as an ordered, kickstart-like prompt sequence with defaults from existing answers.
- [ ] Support `--defaults`, `--answers FILE`, and environment-supplied non-interactive/CI input.
- [ ] Validate types, required values, enums, regexes, and paths; errors identify the variable and file.
- [ ] Never echo or log secret values; mask them in any output.
- [ ] Write resolved non-secret values atomically to an ignored bundle-local config file.
- [ ] Write secrets separately with restrictive permissions; never place them in generated Makefiles, manifests, ARG values, logs, or committed files.
- [ ] Make re-runs idempotent; have `check` verify that every required variable has a valid resolved value.
- [ ] Keep `configure` local: no network, no Podman, no builds.
- [ ] Do not decide how values reach packages yet; that is intentionally deferred (`../DETAILS.md` §16, item 5).

## Makefile generation

- [ ] Define deterministic, target/package-scoped build, artifact, stamp, and manifest path conventions, including an explicit raw/passthrough case (`../DETAILS.md` §16, item 7).
- [ ] Generate one build node per package/target/variant, with one stamp per node; all outputs belong to that node.
- [ ] Generate dependency staging/extraction under `/deps/<package>/<artifact>/`; for raw passthrough artifacts, copy the file at a deterministic path instead of extracting (§7, §16, item 11).
- [ ] Generate explicit Podman build/export commands including `--build-arg BASE_IMAGE=...` and target platform.
- [ ] Generate `.tar.zst` creation (or byte-identical copy for raw passthrough artifacts), hashing, and atomic publication; no successful stamp or partial output on failure.
- [ ] Add rebuild dependencies on recipes, overlays, Containerfiles, targets, ARG values, and dependency artifacts.
- [ ] Keep it non-recursive, deterministic, inspectable, and executable with `make -j`.
- [ ] Ensure the result parses no YAML and invokes neither `klepkg` nor Git.

## Tests and CI

Testing philosophy (pinned):

- **Prefer one e2e test over ten unit tests.** Do not create a lot of narrow, duplicative tests; the end-to-end fixture is the backbone of verification.
- Happy-path behaviour belongs in the e2e fixture, not in a pile of unit tests.
- **If a unit test is created, it must check bad behaviour**: invalid schemas, malformed input, cycles, missing outputs, failed generation, bad diagnostics, nil-able pointer misuse, and other error/failure paths.

- [ ] Build one e2e fixture `base` / `middle` / `app` with two target Containerfiles, owned by `klepkg` tests only.
- [ ] In that fixture cover multiple artifacts from one package, artifact selection by dependents (including a raw passthrough artifact), missing outputs, dependency cycles, no-op rebuilds, leaf/dependency/target-specific changes, failed-build cleanup, and running the generated Makefile without `klepkg`.
- [ ] Add only a small number of negative unit tests for schemas, resolver, `Optional[T]`, `configure`, and Makefile determinism, limited to invalid input and failure paths.
- [ ] Verify secrets never appear in generated files, logs, or manifests.
- [ ] CI: `go vet`, `go test`, cross-builds for `amd64` and `arm64`, static-binary verification, and `SHA256SUMS` generation.

## Documentation

- [ ] Update `klepkg/README.md` with purpose, CLI, schemas, and development commands.
- [ ] Document release/versioning and static-build commands.

## Open decisions

None. Shared decisions and deferrals are recorded in `../DETAILS.md` §16; tool-specific implementation tasks above still stand.
