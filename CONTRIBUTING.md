# Contributing to ROSA
Welcome, and thank you for considering to contribute to ROSA.

## Communication

For internal Red Hat contributors: post your PR link and Jira story in `#forum-rosa-service-engineering` and ping `@rosa-cli-tf-devs` on Red Hat Slack.

## Design source of truth

The ROSA CLI is the design source of truth for all downstream projects (terraform-provider-rhcs, terraform-rhcs-rosa-classic, terraform-rhcs-rosa-hcp). New features and API changes should land here first.

## AI-Assisted Contributions

Start with [AGENTS.md](AGENTS.md), which routes agents to the relevant
tool-agnostic guides in [`guidelines/`](guidelines/).

Tool-specific entrypoints such as [CLAUDE.md](CLAUDE.md) and
[GEMINI.md](GEMINI.md) point back to that router.

`CONTRIBUTING.md` is the authoritative source for contributor workflow, hooks, verification commands, commit format, and PR expectations.

## Contributing Code
To contribute bug fixes or features to ROSA:

- Communicate your intent.
- Optionally install repository hooks with `make install-hooks`; all checks remain mandatory even without automatic hooks.
- Make your changes.
- Test your changes.
- Run `make fmt` to align with the project formatting.
- Open a Pull Request (PR).

Communicate your intent in the form of a JIRA ticket for ROSA CLI work. Commit messages and PR references in this
repository support both `OCM-XXXXX` and `ROSAENG-XXXX` ticket formats. To ensure it is picked up by the ROSA team,
please set `component = rosa` in the ticket. All JIRA's are refined by the team on a weekly cadence.

Be sure to practice good git commit hygiene as you make your changes. Tide squash-merges pull requests, so each pull
request lands as a single commit. Prefer one commit per pull request: amend and force-push your branch for follow-up
changes instead of adding fixup commits, and give reviewers context in the pull request description. We strive to follow
[conventional commits](https://www.conventionalcommits.org/en/v1.0.0/#summary).
In this repository, the conventional-commit type still lives inside the required `OCM-XXXXX | <type>: <message>` or
`ROSAENG-XXXX | <type>: <message>` subject format described below.

Optional automatic hook installation:
```shell
# Install pre-commit. Examples:
#   pip install pre-commit
#   sudo dnf install pre-commit
#   brew install pre-commit
make install-hooks
```

Automatic repository hook installation is optional, but the checks are mandatory for every commit and push.
If `core.hooksPath` is configured, `make install-hooks` preserves it and skips installation.
The only migration is the repository's legacy local `.githooks` setting; an inherited custom setting remains intact.
Do not disable existing hooks or bypass checks. Install `pre-commit` to run checks explicitly even when automatic installation is skipped.

The hooks are configured in `.pre-commit-config.yaml` and perform:
- `pre-commit`: checks merge conflicts and YAML syntax, runs gitleaks, formats staged Go files (imports + gofmt), and adds Apache 2.0 license headers to staged files missing them
- `commit-msg`: validates the commit message format
- `pre-push`: runs format-check, build, version env isolation, lint, documentation lint (Vale), license checks, changed-files coverage, and unit/integration tests
- Installing Vale locally requires a C compiler because the Makefile builds it with `CGO_ENABLED=1`.
- `pre-push` runs against committed content and blocks when staged/unstaged tracked changes are present
- Prow re-runs these checks as required presubmits, so merges are blocked until they pass
- check runs are fail-fast: execution stops at the first failing step
- if you hit any bumps when committing, please let us know

For the exact pre-push and commit-message behavior, see
[`hack/pre-push-hook.sh`](hack/pre-push-hook.sh) and
[`hack/commit-msg-verify.sh`](hack/commit-msg-verify.sh).

To manually run all hooks on all files:
```shell
# Before every commit, check staged changes (including gitleaks):
pre-commit run --hook-stage pre-commit

# Prepare the complete commit message in a file, then validate it:
pre-commit run --hook-stage commit-msg --commit-msg-filename /path/to/commit-message
git commit -s -F /path/to/commit-message

# After committing, with no tracked changes, and before every push:
pre-commit run --hook-stage pre-push --all-files
```

Use the same validated message for the commit. Keep any existing environment hooks enabled.
`pre-commit run --hook-stage pre-commit --all-files` can additionally check all tracked files, but does not replace commit-message or pre-push validation.

Use this aggregated command before pushing:
```shell
make basic-checks                 # format + format-check + build + version-env-isolation + lint + changed-files coverage + unit/integration tests
```

`basic-checks` forces fresh test execution (no Go test cache) for test steps.
Coverage in these check flows evaluates changed Go files only and requires a minimum of 80% of executable changed lines.
Changed-files coverage uses `github.com/vearutop/gocovdiff@v1.4.2` via `go run`; if it is not already in your Go module cache, Go fetches it automatically.

These Make targets provide check subsets and the full pre-push checks:
```shell
make pre-commit-checks
make pre-push-checks
```

`make pre-commit-checks` only formats staged Go files and checks staged-file licenses; it does not replace the full pre-commit stage, including gitleaks.

Use these commands for individual checks:
```shell
make fmt-check
make rosa
make lint
make coverage-changed-files
make test
make govulncheck
```

For Go changes, run `make fmt`, relevant package tests or `make test`,
`make lint`, and `make rosa`. For command or flag changes, also check the
command tree and matching flag contracts described below; run
`make generate-docs` when help text changes. For generated mocks or assets,
run `make generate` and relevant tests. Use `make basic-checks` and
`make pre-push-checks` for broader pre-push confidence.

`make govulncheck` scans the module for known Go vulnerabilities using the pinned
[govulncheck](https://go.dev/doc/security/vuln/) tool. It runs two passes:

- **Source mode** (`./...`) for reachable dependency CVEs in the codebase (including tests).
- **Binary mode** (`./rosa`) for stdlib/toolchain CVEs in the compiled CLI artifact.

The check is enforced by the optional Prow presubmit `govulncheck` and is **not** part of
`pre-push-checks`. It complements the optional Snyk `security` presubmit.

When a vulnerability has no fix available, or a fix cannot be adopted yet (for example
a stdlib fix that requires a newer Go toolchain), add an entry to `.govulncheck-ignore.yaml`
with the GO ID, exact module path, and reason. Remove entries once the fix is adopted.

The ignore wrapper requires `jq` to parse govulncheck JSON output. The OCP builder image
used by ROSA Prow jobs (`container: from: src`) does not include `jq`; `make govulncheck`
downloads a static `jq` binary (currently pinned in `hack/govulncheck.sh`, monitored by
Renovate) into a private `mktemp` directory when it is not already on `PATH`, and verifies the
download against the upstream `sha256sum.txt` for that release. For local runs, install `jq`
or rely on that bootstrap. `yq` is optional; the wrapper falls back to awk when `yq` is not
installed.

Commit message checks are performed by the `commit-msg` hook during commits, or by the explicit commit-msg stage above when repository hooks are not installed.

Formatting helpers:
```shell
make fmt         # formats all Go files under cmd/, pkg/, tests/ and fails if rewrites were needed
make fmt-staged  # formats only staged Go files and fails if rewrites were needed (used by pre-commit hook)
make fmt-check   # verifies formatting without rewriting files
```

If you want to inspect planned execution without running checks:
```shell
make run-checks -- pre-push --list-steps
make run-checks -- pre-push --dry-run
make run-checks -- basic --list-steps
make run-checks -- basic --dry-run
```

Hook scripts are internal and should not be run manually.

The commit message should follow this template:
```shell
(OCM-XXXXX or ROSAENG-XXXX) | <type>[optional scope][!]: <description>

[optional BODY]

[optional FOOTER(s)]
```

For example:
```shell
OCM-6141 | feat: Allow longer cluster names up to 54 chars 

Also allow users to supply an optional domain-prefix to customize the DNS

Signed-off-by: Foo Bar <foo.bar@baz.com>
```

```shell
ROSAENG-6531 | fix: support ROSAENG ticket prefixes in commit validation
```

The commit contains the following structural types, to communicate your intent:

- `fix:` a commit of the type fix patches a bug in your codebase (this correlates with PATCH in Semantic Versioning).
- `feat:` a commit of the type feat introduces a new feature to the codebase (this correlates with MINOR in Semantic
  Versioning).

Types other than `fix:` and `feat:` are allowed:
- `build`: Changes that affect the build system or external dependencies
- `ci`: Changes to our CI configuration files and scripts
- `docs`: Documentation only changes
- `perf`: A code change that improves performance
- `refactor`: A code change that neither fixes a bug nor adds a feature
- `style`: Changes that do not affect the meaning of the code (white-space, formatting, missing semi-colons, etc)
- `test`: Adding missing tests or correcting existing tests
- `chore`: Maintenance changes that do not fit another type

Use `feat` or `fix` for user-visible functionality or behavior changes, including
changes to defaults and interactive behavior. Do not label these changes `chore`.
Reserve `chore` for internal maintenance with no user-facing behavior change; use
`chore(deps)` for dependency updates that should appear in release notes.

Mark breaking commits with `!` after the type or scope (for example,
`feat(cluster)!: change a default`) or a `BREAKING CHANGE:` footer. When applicable,
include the actual impact and migration instructions in that footer, not just a
generic warning. For example:

```text
ROSAENG-1234 | fix!: remove the old configuration flag

BREAKING CHANGE: --old-config was removed; use --config instead.
```

Reviewers should verify that the commit type reflects user-visible impact and that
breaking changes explain any required migration. This is contributor and review
guidance, not automated semantic-impact enforcement.

[!IMPORTANT]
DCO Sign-off Required: Every commit must include a Developer Certificate of Origin (DCO) sign-off line (Signed-off-by: Name <email>). Use git commit -s when committing.

## Release Process and Changelog Automation

The changelog is automatically generated using [`git-cliff`](https://git-cliff.org/)
configured via `cliff.toml`. Only the `CHANGELOG.md` in the default branch
contains the complete changelog history.

**Workflow:**
1. Push a stable release tag (`vX.Y.Z`) to trigger the automation.
2. GitHub Actions automatically generates the changelog from the previous release tag.
3. A PR is created to `master` with the new changelog entry, labeled `changelog`
   to be reviewed.
4. A human reviews and merges that PR.

When a release has breaking commits, a BREAKING CHANGES section appears immediately
below its heading, before FEATURES. Each breaking commit appears only there, with
its impact and migration details when provided. The section is omitted when empty.
Other commits are grouped by conventional commit type into FEATURES, ENHANCEMENTS
(including Bug fixes, Documentation, and Dependencies), and other categories.
Ordinary maintenance types (`test`, `ci`, `build`, `chore`) and internal scopes
(`ci`, `test`, `e2e`) are excluded, except for breaking commits and `chore(deps)`
dependency release notes. Internal scopes still exclude nonbreaking commits.

These conventions apply to future commits; published CHANGELOG entries are not
retroactively regenerated. Historical user-facing commits labeled `chore` can be
omitted by the current filtering policy, so reviewers should account for that
tradeoff when inspecting historical previews.

Contributors do **not** add changelog fragments to feature PRs.

### Manual fallback

To regenerate the entire historical changelog from all stable tags:

```shell
make changelog-bootstrap
```

To generate or update the entry for a specific stable tag:

```shell
make changelog-generate TAG=v1.2.63
```

The helper script auto-installs a pinned `git-cliff` binary when `git-cliff` is
not already available locally.

If the automated PR misses a release window, the historical changelog can be
backfilled manually by regenerating the entry for that stable tag and opening a
normal PR with the updated `CHANGELOG.md`.

All code should be covered by tests. We use [Ginkgo](https://onsi.github.io/ginkgo/). Other third party testing package
will be rejected.

Once you made and tested your changes, create a pull request (PR). In the PR `overview` please link the
jira ticket associated with your change. This should follow the format `JIRA: OCM-XXXX` or `JIRA: ROSAENG-XXXX`. Note the key word `JIRA`,
use of any other key word may result in the bot performing unwanted action to the ticket in JIRA. Please also include in the
`overview` any additional information not in the JIRA that may help set context around your intent. Also include any extra
validation steps which may help reviews to validate the changes.

We work on a Sprint basis, all changes should be tracked by a JIRA. When being worked on these changes should be added to
the current SDA sprint. These sprints are denoted as `SDA - Sprint xxx`. The workflow should be as follows:
- `Todo` will complete in this current sprint
- `In Progress` ticket is currently being worked on
- `Code Review` PR has been created and is being reviewed by the team.
- `Review` Once the changes have been merged, move ticket to `Review` a QE person will be assigned to the ticket and tested.
- `Done` Once QE are satisfied with the change and bugs have been fixed the QE person assigned to your ticket will mark it
  as done

During `Review`, remain assigned to the ticket, so that QE knows who to assign any follow-up bugs to during testing. You
will also be asked to review test cases for this change. QE will supply you with a link to the test cases, if you approve
the test cases add `tc-approved` label to the JIRA, if you need changes to the test cases work with QE in the JIRA comments
to resolve these changes.

# CI
## Prow

This repository is using Prow CI running at https://prow.ci.openshift.org/,
configured in https://github.com/openshift/release repo.

`.golangciversion` file is read by the `lint` job commands there:
https://github.com/openshift/release/blob/master/ci-operator/config/openshift/rosa/openshift-rosa-master.yaml

The `govulncheck` presubmit runs `make govulncheck` and is optional while the check is
being rolled out. Trigger it manually with `/test govulncheck`.

# Style Guide

## Adding a New Command

### Add your Command to expected CLI Structure

We automatically test the structure of the ROSA CLI to ensure commands and command flags are not accidentally added or removed.
When you first create a new command, the test suite will fail because of this.

You need to add your command to the following file [command_structure](cmd/rosa/structure_test/command_structure.yml) in the correct
location within the command tree in order for this test to pass.

You additionally need to create a directory under the [command_args](cmd/rosa/structure_test/command_args) sub-directory 
and create a file called `command_args.yml`. This file should contain a simple yaml list of the `flags` supported by your command.
For example, a command with flag `foo`, `bar`, `bob` would have the following `command_args.yml`:

```yaml
- name: foo
- name: bar
- name: bob
```

## Error Handling in Commands

If you are contributing code, handle errors properly. Do not add direct
`os.Exit()` calls to new command code; existing commands still contain them.
When modifying an existing command, preserve its entrypoint and exit behavior
unless changing that behavior is the scoped task. See
[command guidelines](guidelines/command-guidelines.md) and
[error conventions](guidelines/error-conventions.md).

For new commands, use `Run: run` instead of `RunE: runE` so an error does not
cause **usage info** to be printed.

## Version-gating a feature

In some cases new features have minimal OCP versions.
To add validation for a minimal version, please add the minimal version
const to `features.go` and use the `IsFeatureSupported` function.

# Questions?

If you have any questions about the code or how to contribute, don't hesitate to
[open an issue](https://github.com/openshift/rosa/issues/new) in this repo
