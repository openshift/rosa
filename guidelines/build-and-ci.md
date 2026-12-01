# Build and CI

Use this file for CI image roles, Go toolchain alignment, and release boundaries.
For exact local commands and hooks, use [CONTRIBUTING.md](../CONTRIBUTING.md),
the [Makefile](../Makefile), and the referenced hook scripts.

ROSA uses OpenShift ci-operator (configured in `openshift/release`) and Konflux
(`.tekton/`). Each Dockerfile serves a different job type.

| Dockerfile | Built by | Used for |
|------------|----------|----------|
| `Dockerfile` | Konflux | Shipping CLI zips (product) |
| `Dockerfile.clients` | Prow (main config) | Presubmits: lint, build, test, commits, coverage |
| `images/Dockerfile.e2e` | Prow (e2e/images variants) | E2E runner; promoted as `ci/rosa-aws-cli:latest` |
| `images/Dockerfile.release` | Prow (images-release) | E2E against latest GitHub release (`ci/rosa-aws-cli:release`) |
| `images/Dockerfile.konflux` | Konflux | Konflux E2E only |
| `build/custom-ci-build-root.Dockerfile` | Prow (`build_root.project_image`), not active yet | Planned build root (`pipeline:root`) |

The *container* jobs in the main config — presubmits `lint`, `build`, `test`,
`commits`, `coverage` and `govulncheck`, plus the `publish-coverage`
postsubmit — run inside `rosa-clients` from `Dockerfile.clients`, which copies
the repository during image build. ci-operator does not re-clone into custom
images unless `clone: true`. Not every `tests:` entry is a container test, and
not every step-based entry goes through a workflow. The optional `security`
presubmit in the same config uses `workflow: openshift-ci-security`. Every e2e
entry is step-based: all seven in the e2e-presubmits config use
`workflow: rosa-lifecycle`, and so do most of the scheduled ones, but
`rosa-ocm-resources-f3`, `rosa-day1-negative-f7` and
`rosa-day1-supplemental-f3` declare `test: - ref: rosa-tests` directly with no
workflow. Each step takes its image from the `from:` of its own registry ref,
so resolve the ref before assuming which image a step runs in; none of them
run in `rosa-clients`, so `Dockerfile.clients` is the wrong place to
troubleshoot them.

`.ci-operator.yaml` pins the ci-operator build root (`ocp/builder`).
ci-operator imports that as `pipeline:root` and clones the repo into
`pipeline:src` from it, so the build root is not only clone and image-build
plumbing: the optional `security` job reaches a step that runs on it, through
`workflow: openshift-ci-security` → `chain: openshift-ci-security-snyk` →
`ref: openshift-ci-security-snyk-scan`, which is `from: src`.

`build/custom-ci-build-root.Dockerfile` is the planned replacement build root,
on the same `ubi10/go-toolset` base as `Dockerfile.clients`. It is not active
yet: every rosa config in `openshift/release` still sets
`build_root: from_repository: true`. ci-operator builds a `project_image` build
root from the base branch, not the PR, so this file must reach `master` before
a config can switch to
`build_root: project_image: dockerfile_path: build/custom-ci-build-root.Dockerfile`,
and a PR that edits it is not built with it by its own presubmits; build it
locally with `podman build -f build/custom-ci-build-root.Dockerfile .` instead.
Each config's `build_root` sets either `project_image` or `from_repository`,
and configs on `from_repository` read `.ci-operator.yaml`, so keep that file
until no config uses `from_repository`.

## Go version changes

Keep compilation, presubmits, E2E builds, and product images aligned:

- Update the `go` and `toolchain` directives in `go.mod`. Raising the `go`
  directive also makes `go mod tidy` reflow the `require` blocks; commit that
  reflow, because the presubmit `test` job runs `make verify`.
- Update the `ubi10/go-toolset` tag in `Dockerfile`, `Dockerfile.clients`,
  `images/Dockerfile.e2e`, and `images/Dockerfile.konflux`.
- Keep the `ubi10/go-toolset` tag in `build/custom-ci-build-root.Dockerfile`
  identical to `Dockerfile.clients`, and update the expected `go1.X.Y` in its
  `GOTOOLCHAIN=local go version` check when the Go version changes; the check
  fails the image build when they disagree. Renovate bumps the tag in the
  other Dockerfiles but does not track this file, so mirror every tag bump
  here, including Renovate's.
- Keep the `images/Dockerfile.konflux` runtime stage on the same RHEL major as
  its builder stage: it reuses the builder's Python tree (`/awscli`) and Go
  toolchain, so a mismatch breaks the bundled `aws` CLI.
- Update `renovate.json` `gomod.constraints.go` so it allows the new `go`
  directive, otherwise Renovate's gomod runs fail.
- Drop `.govulncheck-ignore.yaml` stdlib entries the new toolchain fixes.
  Confirm each one at `https://vuln.go.dev/ID/<GO-ID>.json` first.
- Re-pin `.bingo` `golangci-lint` with `bingo get` when the current pin cannot
  parse the new release (`export data version ... greater than maximum
  supported version`). Never hand-edit `.bingo` files.
- Match `.ci-operator.yaml` `build_root_image.tag` to an available
  `ocp/builder:rhel-*-golang-*` for pipeline plumbing. `ocp/builder` publishes
  no `golang-1.27` or `rhel-10-golang-*` tag yet, so it stays on
  `rhel-9-golang-1.26-openshift-4.23`. That does not gate the compiles this
  list is about: no rosa ci-operator config sets `binary_build_commands`, the
  container jobs compile in `rosa-clients`, and each image compiles with the
  `FROM` in its own Dockerfile. The tag is not unused, though — the optional
  `security` job's Snyk scan ref runs `from: src`, which ci-operator builds
  from this image. That job's `SNYK_PRE_EXECUTION_HOOK_CMD` is
  `unset GOFLAGS GOROOT && export GOTOOLCHAIN=auto && go mod tidy && go mod vendor`,
  so with `GOTOOLCHAIN=auto` the Go it actually uses is resolved at run time
  and is not necessarily the toolchain bundled in the build-root image; the
  static configuration does not record which version that is. Move the tag
  forward once a RHEL 10 / Go 1.27 builder exists, or, after
  `build/custom-ci-build-root.Dockerfile` is on `master`, switch the rosa
  configs in `openshift/release` to it.

`images/Dockerfile.release` downloads a released binary and is not tied to
the source Go version. Release-side ci-operator configs are under
`openshift/release/ci-operator/config/openshift/rosa/`. When adding
`.ci-operator.yaml`, set `build_root: from_repository: true` there instead of
duplicating the builder tag.

Do not perform release work or release automation from an agent session.
Treat monthly-release codepaths and user-facing commands with care.
