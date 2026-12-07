# Scope and Principles

The ROSA CLI (`rosa`) helps users manage Red Hat OpenShift Service on AWS clusters through OpenShift Cluster Manager (`OCM`) and perform the specific AWS prerequisite workflows described below. It is not a Kubernetes client or a general-purpose AWS management tool.

## Design principles

- **OCM owns service decisions.** `rosa` submits requests, coordinates workflows, and presents service results. It can validate inputs and check a requested version against options returned by `OCM`. It must not independently decide upgrade eligibility, support status, or other service policy. Propose new service-side checks to `OCM`.
- **Do not access running clusters directly.** `rosa` does not read or modify a running cluster through its Kubernetes or OpenShift APIs, including by invoking `oc` or `kubectl` on the user's behalf. Returning an `OCM`-issued break-glass kubeconfig to the user is in scope; using it to connect to the cluster from `rosa` is not.
- **Do not expand the CLI's AWS capabilities without prior approval.** The AWS workflows below define the boundary. Adding a new AWS workflow or expanding what an existing workflow can read, create, modify, or delete—or broadening the AWS permissions it requires—is a scope change. This applies even if the proposal helps ROSA users or reuses an existing command, AWS API, or CloudFormation template.

## In scope

These are capability areas, not a command inventory. The AWS boundaries below apply even when a change supports another in-scope area.

- **ROSA lifecycle and configuration through `OCM`:** cluster creation and deletion, upgrades, machine and node pools, identity providers, ingress, add-ons, and cluster settings.
- **Account and access workflows:** sign-in, account and region discovery, roles, access requests, and service-issued break-glass credentials.
- **CLI usability and maintenance:** structured output, service-provided logs, shell completion, documentation, local client tooling such as downloading or checking the version of `oc`, and the build, CI, and tests used to maintain `rosa`.

## AWS prerequisites and provisioning

- **Existing prerequisites:** AWS account and quota checks, resource lookups needed to validate ROSA inputs, and IAM role and policy, STS, and OIDC setup for existing ROSA workflows. S3 and Secrets Manager operations for unmanaged OIDC are limited to that workflow; they do not put general bucket or secret management in scope.
- **Existing provisioning exceptions:** `rosa create network` creates a network stack from CloudFormation templates. `rosa create spot-termination-queue` sets up the SQS queue, queue policy, and EventBridge rule for ROSA HCP Spot interruption handling. These commands are exceptions, not precedents. Fixing error handling in `rosa create network` is maintenance; adding VPC peering behind a flag is a scope change.
- **Where to take new provisioning work:** Prefer Terraform or standalone CloudFormation for AWS infrastructure. Use `rosa` for command-driven ROSA operations and the RHCS Terraform provider and ROSA modules when cluster configuration should live in version-controlled infrastructure code. Both approaches cover workflows such as cluster creation; that overlap does not put general AWS provisioning in scope for `rosa`.

## Out of scope

- **Live cluster diagnostics and workload changes.** Use `oc`, `kubectl`, or dedicated cluster tooling to inspect or modify workloads on a running cluster. `rosa` presents results from OCM; it does not query the cluster directly to make service decisions.
- **Local copies of service policy.** Extend `OCM` rather than adding a second eligibility or policy engine to the CLI.
- **General AWS resource management, fleet orchestration, and application delivery.** Use infrastructure-as-code, fleet management, or deployment tools for those workflows.

## How scope changes

In the issue, describe the user problem, what the CLI would gain access to or manage, and why the existing tools are not a better fit. If a scope change is approved, update `SCOPE.md` as part of the change.

New capabilities and integrations that are not clearly covered by this document are out of scope by default. If the fit is unclear, ask in an issue before writing code. Do not implement a scope expansion until the ROSA CLI maintainers explicitly approve it in that issue. Routine fixes, tests, documentation updates, and refactors that preserve supported capabilities do not require separate scope approval.
