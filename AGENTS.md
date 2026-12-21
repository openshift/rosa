# Agent guide for openshift/rosa

This repository contains the public-facing Go CLI for managing Red Hat
OpenShift Service on AWS (ROSA). Start here, then read the documents that
match the change. Shared guidance is tool agnostic and lives in `guidelines/`.
`CLAUDE.md` and `GEMINI.md` point here.

## Preflight: Check Scope First

**Before planning or implementing any change, read [SCOPE.md](SCOPE.md) and apply it to
the requested work.** It defines what the ROSA CLI is for, the AWS boundary, and what
belongs in other tools.

- If the fit is unclear, ask in an issue before writing code.
- Do not implement a capability outside the documented scope unless the ROSA CLI
  maintainers have explicitly approved it in that issue. Record that approval in the
  issue; an accompanying edit to `SCOPE.md` is not approval on its own.
- Routine fixes, tests, documentation updates, and refactors that preserve supported
  capabilities do not need separate scope approval.

Only after the change is in scope, continue with the guidance below.

| When working on | Read |
|-----------------|------|
| Whether the work belongs in this CLI at all | [Scope and principles](SCOPE.md) — read this first |
| Repository layout, CLI/core boundaries, or migration | [Architecture](guidelines/ARCHITECTURE.md); [package classification](guidelines/refactor/pkg-architecture.md) for `pkg/` refactors |
| Cobra commands, flags, prompts, output, or Platform API dispatch | [Command guidelines](guidelines/command-guidelines.md) |
| Reusable `pkg/` workflows, Request/Result types, or validation | [Workflow conventions](guidelines/workflow-conventions.md) |
| Error creation, wrapping, translation, or exit behavior | [Error conventions](guidelines/error-conventions.md) |
| Progress, warnings, success messages, human versus machine-readable output, or diagnostic logging | [Message and output taxonomy](guidelines/message-taxonomy.md) |
| Structured logging fields and levels, `pkg/log` usage, or the reporter-to-log migration path | [Structured logging conventions](guidelines/structured-logging.md) |
| A workflow reporting progress or a non-blocking warning without printing | [Progress and warning contracts](guidelines/progress-warning-contracts.md) |
| Context ownership, propagation, cancellation, or retry/polling loops | [Context conventions](guidelines/context-conventions.md) |
| AWS-facing code, prerequisites, or product-facing setup text | [AWS guidelines](guidelines/aws-guidelines.md) |
| Go code and review | [Go guidelines](guidelines/go-guidelines.md) |
| Tests, generated files, command structure, or verification | [Testing guidelines](guidelines/testing-guidelines.md) |
| Credentials, secrets, or scanning | [Security](guidelines/security.md) |
| CI images, Go version alignment, or release boundaries | [Build and CI](guidelines/build-and-ci.md) |
| Compatibility, sensitive changes, or human review | [Change review](guidelines/change-review.md) |
| Project overview, installation, or user setup | [README](README.md) |
| Hooks, exact commands, commits, and contributor workflow | [Contributing](CONTRIBUTING.md), [Makefile](Makefile), and the referenced hook scripts |
| Preparing a PR | [PR template](.github/pull_request_template.md) |

## Repository Scope

- [`SCOPE.md`](SCOPE.md) is the authoritative statement of what this CLI is for and how its scope changes. The points below summarize how to work inside it.
- `openshift/rosa` is the ROSA CLI: a public-facing Go CLI for managing Red Hat OpenShift Service on AWS (ROSA).
- This repository ships frequently and supports real customer workflows. Be conservative. Small mistakes can break release builds, presubmits, E2E flows, or user-facing command behavior.
- The human submitter owns every change. Agents are helpers, not decision makers.
- Do not perform release work or release automation from an agent session.
- Do not duplicate code from the Go standard library or third-party dependencies when an existing implementation already covers the need.

## Key Reference Files

- `SCOPE.md`
  - What the ROSA CLI is for, its design principles, the in-scope and out-of-scope areas, the AWS prerequisite and provisioning boundary, and how a scope change is proposed and approved.
- `CONTRIBUTING.md`
  - Contributor workflow, hook installation, required local checks, commit format, and CI expectations.
- `Makefile`
  - Supported local build, test, format, and generation commands.
- `.github/pull_request_template.md`
  - Required PR structure, validation notes, and reviewer-facing checklist.
- `.pre-commit-config.yaml`
  - Pre-commit, commit-message, and pre-push hook configuration.
- `hack/pre-push-hook.sh`, `hack/commit-msg-verify.sh`
  - Exact local validation and commit-message behavior used by the configured hooks.
- `cmd/rosa/structure_test/command_structure.yml`
  - CLI command tree contract.
- `cmd/rosa/structure_test/command_args/**/command_args.yml`
  - Supported flag contract for each command.

## Docs Index

- `guidelines/ARCHITECTURE.md`
  - High-level CLI layering, external-system boundaries, and change-risk hotspots.
- `guidelines/aws-guidelines.md`
  - AWS and ROSA architecture checks, prerequisite handling, secret safety, and dependency-bump guardrails.
- `guidelines/command-guidelines.md`
  - CLI command authoring expectations, structure-test alignment, and reporter/output patterns.
- `guidelines/testing-guidelines.md`
  - Test style, generated-file boundaries, validation paths, and PR-readiness checklist use.
- `guidelines/workflow-conventions.md`
  - Request and Result type naming, construction, optional-value handling, and the lifecycle for reusable workflow functions in `pkg/`.
- `guidelines/security.md`
  - Secret handling, gitleaks policy, and credential safety expectations.
- `guidelines/error-conventions.md`
  - Error handling at the CLI/core boundary: wrapping, typed errors, CLI translation, exit codes, and diagnostic context.
- `guidelines/structured-logging.md`
  - Relationship between reporter output and structured logging, contextual fields and levels, workflow propagation, and the reporter migration path.
- `guidelines/message-taxonomy.md`
  - Message and output categories (progress, final results, warnings, errors, diagnostic logging, machine-readable output), their layer ownership, and interactive/non-interactive behavior.
- `guidelines/progress-warning-contracts.md`
  - The `pkg/status.Observer` contract a workflow uses to report progress and non-blocking warnings without printing, how it relates to `Result`, and the CLI-side adapter.
- `guidelines/context-conventions.md`
  - `context.Context` ownership and propagation rules for workflows doing I/O, remote calls, polling, or retries: the single root at `rosa.DefaultRunner`, why a workflow must never replace a caller's context, the cancellation-respecting retry/polling loop shape, and when a value may ride on `ctx` versus needing an explicit parameter.

## Codebase Map

- `cmd/rosa/`
  - Cobra commands and CLI wiring.
- `pkg/`
  - Business logic, services, helpers, AWS integration, OCM integration, output, and interaction layers.
- `pkg/aws/`
  - AWS SDK integrations plus interfaces and generated mocks.
- `pkg/ocm/`
  - OpenShift Cluster Manager API integrations.
- `pkg/output/`, `pkg/reporter/`, `pkg/interactive/`
  - User-facing messages, reporter behavior, and interactive flows.
- `tests/e2e/`
  - End-to-end tests and environment-dependent coverage.
- `cmd/docs/`
  - CLI documentation generation.
- `templates/`
  - CloudFormation and other templated assets.
- `assets/bindata.go`
  - Generated asset file. Do not edit by hand.
- `pkg/*/mocks/`, `cmd/create/idp/mocks/`
  - Generated mocks. Do not edit by hand.
- `go.mod`, `go.sum`
  - Go module dependencies. `vendor/` is not committed (it is gitignored); do not reintroduce it.

## CI Container Images

ROSA uses **OpenShift ci-operator** (config in `openshift/release`) and **Konflux** (`.tekton/`). Each Dockerfile serves a different job type.

| Dockerfile | Built by | Used for |
|------------|----------|----------|
| `Dockerfile` | Konflux | Shipping CLI zips (product) |
| `Dockerfile.clients` | Prow (main config) | Presubmits: lint, build, test, commits, coverage |
| `images/Dockerfile.e2e` | Prow (e2e/images variants) | E2E runner; promoted as `ci/rosa-aws-cli:latest` |
| `images/Dockerfile.release` | Prow (images-release) | E2E against latest GitHub release (`ci/rosa-aws-cli:release`) |
| `images/Dockerfile.konflux` | Konflux | Konflux E2E only |
| `build/custom-ci-build-root.Dockerfile` | Prow (`build_root.project_image`), not active yet | Planned build root (`pipeline:root`) |

- The **container** jobs in the main config — presubmits `lint`, `build`, `test`, `commits`, `coverage`, `govulncheck`, plus the `publish-coverage` postsubmit — run inside **`rosa-clients`** (from `Dockerfile.clients`), not `ocp/builder` directly. `Dockerfile.clients` **COPY**s the repo at image build; ci-operator does not re-clone into custom images unless `clone: true`.
- Not every `tests:` entry is a container test, and not every step-based entry goes through a workflow. The optional **`security`** presubmit in the main config uses `workflow: openshift-ci-security`. Every e2e entry is step-based: all seven in the e2e-presubmits config use `workflow: rosa-lifecycle`, and so do most of the scheduled ones, but `rosa-ocm-resources-f3`, `rosa-day1-negative-f7` and `rosa-day1-supplemental-f3` declare `test: - ref: rosa-tests` directly with no workflow. Each step takes its image from the `from:` of its own registry ref, so resolve the ref before assuming which image a step runs in; none of them run in `rosa-clients`, so `Dockerfile.clients` is the wrong place to troubleshoot them.
- Prow E2E runs inside **`rosa-aws-cli`** (from `images/Dockerfile.e2e`). The e2e-presubmits config builds that image in its own `images:` stanza; the scheduled e2e config instead consumes the promoted `ci/rosa-aws-cli:latest` through `base_images`.
- **`.ci-operator.yaml`** pins ci-operator `build_root` (`ocp/builder`). ci-operator imports that as `pipeline:root` and clones the repo into `pipeline:src` from it, so the build root is not only clone and image-build plumbing: the optional `security` job reaches a step that runs on it. Its chain is `workflow: openshift-ci-security` → `chain: openshift-ci-security-snyk` → `ref: openshift-ci-security-snyk-scan`, and that ref is `from: src`.
- **`build/custom-ci-build-root.Dockerfile`** is the planned replacement build root, on the same `ubi10/go-toolset` base as `Dockerfile.clients`. It is not active yet: every rosa config in `openshift/release` still sets `build_root: from_repository: true`. ci-operator builds a `project_image` build root from the base branch, not the PR, so this file must reach `master` before a config can switch to `build_root: project_image: dockerfile_path: build/custom-ci-build-root.Dockerfile`, and a PR that edits it is not built with it by its own presubmits; build it locally with `podman build -f build/custom-ci-build-root.Dockerfile .` instead. Each config's `build_root` sets either `project_image` or `from_repository`, and configs on `from_repository` read `.ci-operator.yaml`, so keep that file until no config uses `from_repository`.

### Bumping the Go version

Update these together so compile, presubmits, E2E builds, and product images stay aligned:

- `go.mod` — `go` and `toolchain` directives. Raising the `go` directive also makes `go mod tidy` reflow the `require` blocks, so commit that reflow (presubmit `test` runs `make verify`).
- `Dockerfile`, `Dockerfile.clients`, `images/Dockerfile.e2e`, `images/Dockerfile.konflux` — `ubi10/go-toolset` tag
- `build/custom-ci-build-root.Dockerfile` — keep its `ubi10/go-toolset` tag identical to `Dockerfile.clients`, and update the expected `go1.X.Y` in its `GOTOOLCHAIN=local go version` check when the Go version changes; the check fails the image build when they disagree. Renovate bumps the tag in the other Dockerfiles but does not track this file, so mirror every tag bump here, including Renovate's.
- `images/Dockerfile.konflux` runtime stage — keep it on the same RHEL major as its builder; it reuses the builder's Python tree (`/awscli`) and Go toolchain.
- `renovate.json` — `gomod.constraints.go` (must allow the new `go` directive, or Renovate's gomod runs fail)
- `.govulncheck-ignore.yaml` — drop stdlib entries the new toolchain fixes; verify each ID at `https://vuln.go.dev/ID/<GO-ID>.json`
- `.bingo/` — the pinned `golangci-lint` must support the new Go release, or `make lint` fails with `export data version ... greater than maximum supported version`. Re-pin with `bingo get`, never by hand.
- `.ci-operator.yaml` — `build_root_image.tag` (match an available `ocp/builder:rhel-*-golang-*` for pipeline plumbing; presubmit compile uses `Dockerfile.clients`). `ocp/builder` currently publishes no `golang-1.27` or `rhel-10-golang-*` tag, so this stays on `rhel-9-golang-1.26-openshift-4.23`. That does not gate the compiles this checklist is about: no `openshift/rosa` ci-operator config sets `binary_build_commands`, the container jobs compile in `rosa-clients`, and each image compiles with the `FROM` in its own Dockerfile. The tag is not unused, though — the optional `security` job's Snyk scan ref runs `from: src`, which ci-operator builds from this image. That job sets `SNYK_PRE_EXECUTION_HOOK_CMD` to `unset GOFLAGS GOROOT && export GOTOOLCHAIN=auto && go mod tidy && go mod vendor`, so with `GOTOOLCHAIN=auto` the Go it actually uses is resolved at run time and is not necessarily the toolchain bundled in the build-root image; the static configuration does not record which version that is. Move this tag forward once a RHEL 10 / Go 1.27 builder is published, or, after `build/custom-ci-build-root.Dockerfile` is on `master`, switch the rosa configs in `openshift/release` to it.

Not tied to source Go version: `images/Dockerfile.release` (downloads a released CLI binary from GitHub).

Release-side ci-operator configs live under `openshift/release` in `ci-operator/config/openshift/rosa/`. When adding `.ci-operator.yaml`, set `build_root: from_repository: true` in those files instead of duplicating the builder tag.

## Working Rules

- Keep Cobra-specific logic in `cmd/`; keep non-Cobra logic in `pkg/`.
- Use existing package patterns before inventing new abstractions. The machinepool commands are a strong reference for newer command structure.
- Prefer existing helpers and functions when they already fit the task.
- Follow the command entrypoint and exit pattern already established in the nearest comparable command area.
- Many ROSA commands use `Run: run`; do not switch a command area between `Run` and `RunE`, or add/remove direct `os.Exit()` calls, unless the surrounding pattern already does so and the change keeps behavior consistent.
- Keep error handling consistent with the surrounding package, especially reporter usage, exit behavior, and wrapped error messages.
- Follow repo naming conventions, including the existing acronym style such as `variableNameEndingWithAcronymHcp`.
- Respect generated-file boundaries. If a change requires regenerating mocks or assets, use the documented generator path instead of hand-editing output.

### Code readability

Apply to new and changed code in implementation, tests, and examples.

- **Naming**: Name variables for what they carry, not for their type or the call chain that produced them (`cluster` over `clusterObject`, `region` over `awsRegionValue`). In small scopes a short name is enough; in wider scopes spell out what distinguishes the value.
- **Helpers and indirection**: Keep single-use logic inline. Extract a helper when its name states a rule the inline code would not show, when it makes the caller easier to follow, or when the logic repeats. Do not add pass-through wrappers around a single call, one-off types built and consumed in one place, or intermediate variables for values used once on the next line.
- **Comments**: Explain what the reader cannot tell from the code, in one line. Keep required Go doc comments, invariants, bounds, security rationale, and upstream references. Keep task and ticket history in the PR or commit, not in code. Update or remove comments that are outdated, wrong, or no longer match the code they describe.

## Command Authoring Rules

When adding or changing a CLI command:

- Update `cmd/rosa/structure_test/command_structure.yml` when the command tree changes.
- Update or add the matching `cmd/rosa/structure_test/command_args/.../command_args.yml` file when supported flags change.
- Keep user interaction, prompting, and display logic aligned with existing `output`, `interactive`, and reporter patterns.
- Prefer placing business logic in `pkg/` and keeping Cobra command files thin.
- Review similar commands in the same area before adding new flags, validation, or flow control.

## Hyperfleet Dispatch Pattern

Each command that supports the Platform API (hyperfleet) path uses a `dispatch` function
as the Cobra `Run:` entrypoint. The dispatch checks `hyperfleet.Enabled()` and routes to
either the v2 runner (once implemented) or the original v1 `run()` function. Until a v2
runner exists, the enabled path reports an unsupported-command error and exits.

When adding hyperfleet support to a command:

- Implement the v2 logic in a separate `run_v2.go` file inside the command package.
  Use the name `runV2` for the entrypoint function. Avoid using product names like
  "hyperfleet" in file or function names under `cmd/` — use `v2` instead.
- Replace the stub error in `dispatch.go` with a call to `runV2`.
- Do not modify the original `run()` function or add hyperfleet conditionals inside it.
- Keep the v2 runner self-contained: it should build its own runtime
  (e.g., `NewRuntime().WithHyperFleet()`) without affecting the v1 path.

## Tests And Verification

- Installing repository hooks with `make install-hooks` is optional. All configured checks remain mandatory; when hooks are not installed, run the explicit pre-commit, commit-msg, and pre-push stage commands in `CONTRIBUTING.md`.
- Do not bypass local hooks or verification gates (`git commit --no-verify`, `SKIP=gitleaks`).
- Do not bypass gitleaks; it runs in the pre-commit hook via `.pre-commit-config.yaml`. Prefer fixing findings; allowlist only justified mocks in `.gitleaks.toml` (see `guidelines/security.md` and `CONTRIBUTING.md`).
- Common checks:
  - `make fmt`
  - `make fmt-check`
  - `make lint`
  - `make test`
  - `make basic-checks`
  - `make pre-push-checks`
  - `make rosa`
  - `make generate`
  - `make generate-docs`
- Use the developer checklist in `.github/pull_request_template.md` as the final PR-readiness pass for validation, manual testing, docs updates, and risk notes.
- Add focused automated tests when behavior changes in a way that could regress.
- Do not change tests to accommodate broken behavior. Tests should prove correctness, not hide regressions.
- Use Ginkgo v2 and Gomega in the style already used by the surrounding package.
- Generated mocks must come from `make generate`, not manual edits.
- Do not run `go mod tidy` or `make verify` unless the task explicitly requires dependency-state changes or the user asked for that workflow. `make verify` rewrites dependency state.

## AWS And Product Truth Sources

When work touches AWS-facing behavior, user-facing docs, setup instructions, or architecture wording, prefer official product docs over memory.

Use these sources first:

- [Red Hat ROSA documentation](https://docs.redhat.com/en/documentation/red_hat_openshift_service_on_aws/4/html/about/welcome-index)
- [AWS ROSA architecture](https://docs.aws.amazon.com/rosa/latest/userguide/rosa-architecture-models.html)
- [Set up to use ROSA](https://docs.aws.amazon.com/rosa/latest/userguide/set-up.html)
- [Create a ROSA with HCP cluster using the ROSA CLI](https://docs.aws.amazon.com/rosa/latest/userguide/getting-started-hcp.html)
- [AWS CLI install](https://docs.aws.amazon.com/cli/latest/userguide/getting-started-install.html)
- [AWS CLI configuration files](https://docs.aws.amazon.com/cli/latest/userguide/cli-configure-files.html)

Cross-check the docs when the change involves:

- HCP versus classic architecture wording or behavior
- STS, IAM, OIDC, or AWS account prerequisites
- VPC, subnet, PrivateLink, DNS, or quota assumptions
- AWS CLI installation, profiles, credentials, or config examples
- User-facing setup or troubleshooting guidance

- Do not invent AWS or ROSA product behavior when the official docs already define it.
- Do not silently bump AWS SDK, OCM SDK, or related dependency versions. If a dependency bump is required, call it out explicitly, explain why, and validate downstream impact.

## Commit And PR Expectations

- Commit subject format:
  - `OCM-XXXXX | <type>[optional scope][!]: <description>` or `ROSAENG-XXXX | <type>[optional scope][!]: <description>`
- Allowed types include:
  - `feat`, `fix`, `docs`, `style`, `refactor`, `test`, `chore`, `build`, `ci`, `perf`
- Tide squash-merges PRs in this repo, so each PR lands as a single commit. Prefer one commit per PR, as CONTRIBUTING.md describes: amend and force-push the PR branch for follow-up changes instead of stacking fixup commits, and use the commit subject format for the PR title.
- Use `.github/pull_request_template.md` for every PR.
- Explain both what changed and why it changed.
- Link Jira and any related PRs or docs.
- Include reproducible validation steps and call out any risk, limitation, or follow-up work.

## Agent-Facing File Layout

- `SCOPE.md`
  - Scope and principles for the CLI. Read before planning or implementing any change.
- `AGENTS.md`
  - Central repo-local guidance for agents in this repository.
- `CONTRIBUTING.md`
  - Canonical contributor workflow and validation reference for humans and agents.
- `CLAUDE.md`
  - Thin Claude-specific entrypoint that imports this file.
- `GEMINI.md`
  - Thin Gemini-specific entrypoint that points back here.
- `guidelines/ARCHITECTURE.md`
  - Repository architecture context that should stay stable across agent tools.
- `guidelines/*-guidelines.md`
  - Domain-specific guidance that `AGENTS.md` indexes instead of duplicating.
- `.cursor/rules/`
  - Tool-specific reinforcement of the rules in this file.
- `.claude/skills/`
  - Small ROSA-specific workflows that package repeatable tasks without replacing this file.

## Human-In-The-Loop Triggers

- A change wants to bump `aws-sdk-go-v2`, `ocm-sdk-go`, Cobra, Ginkgo, or otherwise requires `go mod tidy` or broad dependency rewrites.
- A new feature or command flow appears to duplicate an existing ROSA workflow, Jira ticket, or merged PR and the intended scope is unclear.
- The change touches login, authentication, token storage, keyrings, credentials, STS, IAM, OIDC, break-glass, or other security-sensitive paths.
- The change alters command structure, flags, prompts, JSON output, or user-facing setup behavior in a way that may affect backward compatibility.
- Generated files, structure tests, or broader test expectations change in ways that are larger than the task appears to justify.

## Dependency Review

Applies when any `go.mod` changes dependency versions or replacements,
including Renovate PRs. Reviewers and review tools, including CodeRabbit,
assess compatibility from their own evidence instead of requiring the author
to supply a dependency impact report. `.coderabbit.yaml` restates this section
for the CodeRabbit walkthrough summary, `go.mod` review, and dependency
pre-merge check; those instructions guide automated review and do not
guarantee enforcement.

- Dependency Impact Report: for each changed module, state the old and new
  versions or replacement targets, upstream release notes and source
  comparisons inspected (including intermediate releases, or that evidence was
  unavailable), affected usage and call paths (including code outside the
  diff), behavior changes that reach those paths, and remaining verification
  gaps.
- Evidence: do not infer compatibility from compilation, unrelated CI, a
  patch-version bump, or release-note titles alone. Distinguish source
  inspection from runtime verification.
- Blocking: only a demonstrated incompatibility, or a concrete upstream
  behavior change that reaches affected CLI behavior (commands, flags, prompts,
  output, login, or OCM and AWS requests) without the targeted compatibility
  tests needed to verify it. State the failure condition and the exact checks
  required. Passing targeted tests or an explicit maintainer decision accepting
  a documented support-policy change resolves the finding.
- Warning: incomplete or unavailable evidence, or relevant upstream changes
  whose impact remains unresolved.
- Informational: optional improvements, new features, and simplification
  opportunities.

## Safety Reminders

- Be cautious with monthly-release codepaths and user-facing commands.
- Be cautious when touching AWS and OCM integration flows.
- Do not edit generated files directly.
- Do not weaken tests.
- Do not perform release work from an agent session.
