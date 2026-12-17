# Progress And Warning Reporting Contracts

## Scope

Use this file when a reusable workflow in the core layer (`pkg/`) needs to
communicate progress through its steps or a non-blocking warning to its
caller, without printing to a terminal itself. It defines the `pkg/status`
contract that makes this possible. See
[ARCHITECTURE.md](ARCHITECTURE.md#boundary-rules) for the CLI/core layer
split this contract assumes, [workflow-conventions.md](workflow-conventions.md)
for the Request/Result lifecycle it sits alongside, and
[message-taxonomy.md](message-taxonomy.md) for where "progress" and
"warning" fit among all of a command's other output categories.

## Principle

A workflow function already returns `(Result, error)`. That pair answers
"what happened" once the workflow is done. It does not answer "what is
happening now," and `Result` by design can never carry an in-flight
narration of its steps (see
[workflow-conventions.md's "Result Must Not Contain"](workflow-conventions.md#what-a-result-must-not-contain)).
Before this contract, a workflow had no way to report "ensured role 'x'"
the moment it happened, other than violating
[ARCHITECTURE.md's boundary rules](ARCHITECTURE.md#boundary-rules) and
calling `reporter.Infof` directly from `pkg/` (the kind of legacy CLI
dependency `pkg/ocm/clusters.go` still has today, the pattern
[ARCHITECTURE.md's "Current State"](ARCHITECTURE.md#current-state) describes
as not yet migrated, and that
[ARCHITECTURE.md's "Migration Guidelines"](ARCHITECTURE.md#migration-guidelines)
says new `pkg/` functions must not introduce).

`pkg/status.Observer` closes that gap without creating a new exception to
the boundary rules. A workflow never writes anywhere. It calls a plain Go
interface method with a plain Go struct. Whether that call ends up on a
terminal, in a log, in a channel nobody drains, or nowhere at all is
entirely the caller's decision. This is also why `Observer` needs no carve-out
in [ARCHITECTURE.md's rule that core functions never print to stdout/stderr](ARCHITECTURE.md#boundary-rules):
the workflow itself still never touches a stream.

## The Contract

`pkg/status` ([`status.go`](../pkg/status/status.go)) defines:

```go
// Code identifies a specific, stable step or condition a workflow reports.
type Code string

// ProgressEvent reports that a workflow has reached a specific step.
type ProgressEvent struct {
    Code    Code
    Message string
}

// Warning reports a non-blocking condition a workflow encountered while still
// completing successfully.
type Warning struct {
    Code    Code
    Message string
}

// Observer receives a workflow's progress and warning events.
type Observer interface {
    Progress(ProgressEvent)
    Warn(Warning)
}

// Discard is an Observer that ignores every event.
var Discard Observer = FuncObserver{}

// FuncObserver adapts two plain functions into an Observer.
type FuncObserver struct {
    OnProgress func(ProgressEvent)
    OnWarn     func(Warning)
}
```

`pkg/status` has no dependencies of its own (see its classification in
[pkg-architecture.md](refactor/pkg-architecture.md)), so any core workflow
package can import it the same way every workflow already imports
`pkg/errors` for `rosaerrors.ValidationError`.

### Success stays out of this contract entirely

`Observer` has no method for "the operation succeeded" or "here is the
result." That is still the ordinary `(Result, error)` return value, exactly
as [workflow-conventions.md](workflow-conventions.md#result-types) already
specifies. `Observer` only ever carries *in-flight* signals. This is what
makes progress and success distinguishable by construction rather than by
convention someone has to remember: they are not two variants of the same
event type, they are two different mechanisms.

### Errors never flow through Observer either

`Observer` has no `Warn`-adjacent method for failures, and a workflow must
never call `Warn` to narrate a failure in progress. An unrecoverable
condition is always the workflow's returned `error`, untouched by this contract. A
multi-step workflow may legitimately emit `Progress` for steps that
succeeded before a later step fails. That is not a contradiction: `Observer`
is a truthful real-time narration of what already happened, not a
provisional log that gets revised if something later fails. See
[error-conventions.md](error-conventions.md#reporter-for-recoverable-messages)
for how the returned error is still translated to `reporter.Errorf` +
`os.Exit(1)` by `rosa.DefaultRunner`, completely independently of anything
reported through `Observer`.

### A `Warning` reported through `Observer` must also land in `Result`

`status.Warning` is the same type
[workflow-conventions.md specifies for `Result.Warnings`](workflow-conventions.md#what-a-result-contains).
A workflow that calls `observer.Warn(w)` for a condition must also append
that same `w` to its `Result`'s warnings field. `Observer` is a
notification side-channel. `Result` stays the single source of truth for
`--output json/yaml`. This is what makes the `--output json`/`--output
yaml` *payload* identical regardless of which `Observer` was wired up, true
by construction: `output.Print(result)` is always built from `Result`,
never from anything `Observer` received, whether the caller passed
`status.Discard` or an `Observer` that renders every event. That does not
by itself guarantee an identical byte stream on `stdout`/`stderr`: an
`Observer` that renders through `reporter.NewObserver(r.Reporter)`
unconditionally would still print `Progress`/`Warn` text ahead of the
JSON/YAML result. Getting that stream byte-identical too, not just the
payload, is the CLI adapter's job: see
[The CLI-Side Adapter](#the-cli-side-adapter) below for the
`roleReporter`/`discardReporter{}` pattern that suppresses `Observer`
rendering under `--output json/yaml`.

```go
// Illustrative: no workflow does this yet (see "Representative Workflow"
// below for why). A future workflow with a real non-blocking condition would
// do both of these, not one or the other:
w := status.Warning{Code: "mypkg.something-happened", Message: "..."}
observer.Warn(w)
result.Warnings = append(result.Warnings, w)
```

### `Code`: a shared type, not a central registry

`Code` is a defined string type shared across every workflow, the same way
`rosaerrors.ValidationError` is one shared error type every
`Request.Validate()`-based workflow uses (see
[error-conventions.md](error-conventions.md#rosaerrorsvalidationerror-the-one-shared-classification-every-workflow-uses)).
Unlike `ValidationError`, though, `Code`'s *values* are not centralized in
`pkg/status`. Each workflow package declares its own `Code` constants next
to the workflow that emits them:

```go
// pkg/iamserviceaccount/create.go
const (
    ProgressRoleEnsured          status.Code = "iamserviceaccount.role-ensured"
    ProgressPolicyAttached       status.Code = "iamserviceaccount.policy-attached"
    ProgressInlinePolicyAttached status.Code = "iamserviceaccount.inline-policy-attached"
)
```

This follows Kubernetes' own convention for `Reason` on Events and
Conditions: each controller owns its own reason strings locally, with no
central enum file every unrelated change has to touch. A central registry
in `pkg/status` would also be a layering mistake: it would make `pkg/status`
know about IAM roles, machine pools, and every other domain that ever
reports a `Code`, when `pkg/status` is supposed to know about none of them.

The recommended value format is `"<package>.<kebab-case-step>"`, so codes
stay readable across workflows (e.g. in a shared log search) without
requiring coordination to add a new one.

## Where `Observer` Lives In A Workflow Signature

`Observer` is a required parameter, positioned with a workflow's `Client`
interface, the same way `client` already is:

```go
func (s *Service) CreateIAMServiceAccount(
    ctx context.Context,
    client CreateIAMServiceAccountClient,
    observer status.Observer,
    req CreateIAMServiceAccountRequest,
) (*CreateIAMServiceAccountResult, error)
```

A caller that wants no events passes `status.Discard`. Not every workflow
needs this parameter: a one-shot `DeleteMachinePool(ctx, client, req) error`
with nothing meaningful to narrate does not declare it, the same way not
every workflow needs a `Result` type. Only declare `Observer` on a workflow
that has real steps or real non-blocking conditions worth reporting.

### The rule for future cross-cutting concerns

This parameter exists because `Observer` calls are part of the workflow's
observable, testable contract: a unit test can assert exactly which
`Progress`/`Warn` calls happened, in what order, the same way a test
already asserts exactly which `Client` calls happened. That is the test to
apply before giving some future cross-cutting concern (tracing, cancellation,
anything else) its own parameter too:

> **A cross-cutting concern gets a parameter only if it is a collaborator
> whose calls are part of the workflow's observable, testable contract.
> Everything else rides on `ctx`.**

Cancellation and deadlines are already `ctx`'s job in idiomatic Go
(`ctx.Done()`); see [context-conventions.md](context-conventions.md) for the
full ownership and propagation contract that implies, including the
cancellation-respecting shape a retry or polling loop must take. A future
tracing span would be retrieved the same way
`pkg/log`'s structured logger already is: `log.FromContext(ctx)` /
`trace.SpanFromContext(ctx)`, with zero signature changes, because nobody
writes a test asserting "a trace span was started" as a correctness
requirement. `Observer`, like `Client`, fails that test in the other
direction: its calls *are* the behavior being specified, so it earns an
explicit parameter. Applying this test consistently means adding `Observer`
here does not set a precedent that the next cross-cutting idea also needs a
parameter. Most of them will not.

## The CLI-Side Adapter

`pkg/reporter` provides the only concrete `Observer` today, since `cmd/`
(and eventually `internal/cli/`) is the one layer allowed to hold a
`reporter.Logger`:

```go
// pkg/reporter/observer.go
func NewObserver(r Logger) status.Observer {
    return status.FuncObserver{
        OnProgress: func(e status.ProgressEvent) { r.Infof("%s", e.Message) },
        OnWarn:     func(w status.Warning) { r.Warnf("%s", w.Message) },
    }
}
```

`Progress` becomes `Infof` (stdout). `Warn` becomes `Warnf` (stderr), with
the same output-mode behavior as any other call on the `Logger` passed in:
a plain `r.Reporter` (`StructuredReporter`-wrapped by `NewRuntime()`) would
reformat it as `{"warning": "..."}` under `--output json/yaml`, per
[message-taxonomy.md](message-taxonomy.md#machine-readable-output-is-not-built-from-console-messages).
That would be redundant with the same warning already required to be on
`Result.Warnings` (see above), which is why, exactly like `Progress`, a
command should pass the same output-mode-aware `Logger` it uses for
everything else reached through `rolebridge` (see the `roleReporter` swap
to `discardReporter{}` under `--output json/yaml` in the Representative
Workflow below), so an `Observer`-rendered warning is fully suppressed in
that mode and `Result.Warnings` stays the single machine-readable source.
`Code` is not rendered to the terminal. It exists for a future non-CLI
consumer (a TUI, a REST API) that would implement its own `Observer` and
switch on `Code` instead of parsing `Message`. No such consumer exists yet,
and none is required to exist before this contract is useful: `reporter.NewObserver`
is sufficient today because `cmd/` is still the only caller.

## Representative Workflow: `iamserviceaccount create`

`pkg/iamserviceaccount/create.go`'s `CreateIAMServiceAccount` takes `observer
status.Observer` and reports progress after each step that can take a
moment and is worth narrating:

```go
observer.Progress(status.ProgressEvent{
    Code:    ProgressRoleEnsured,
    Message: fmt.Sprintf("Ensured IAM role '%s'", roleName),
})

for _, policyARN := range req.PolicyARNs {
    if err := client.AttachRolePolicy(ctx, roleName, policyARN); err != nil {
        return nil, fmt.Errorf("failed to attach policy '%s' to role '%s': %w", policyARN, roleName, err)
    }
    observer.Progress(status.ProgressEvent{
        Code:    ProgressPolicyAttached,
        Message: fmt.Sprintf("Attached policy '%s' to role '%s' (%s)", policyARN, roleName, roleARN),
    })
}
```

`cmd/create/iamserviceaccount/cmd.go` wires the CLI-side adapter in:

```go
// roleReporter is r.Reporter, or a discardReporter{} under --output
// json/yaml, so neither EnsureRole's legacy Infof call inside rolebridge
// nor an observer.Progress event can print ahead of the JSON/YAML result.
adapter := rolebridge.New(r.AWSClient, roleReporter)
// AttachRolePolicy's own Infof call would duplicate observer.Progress's
// ProgressPolicyAttached event for the same step, so it always gets a
// discard reporter instead, regardless of output mode. It calls aws.Client
// directly rather than wrapping it in a second rolebridge.Client, since
// rolebridge would only ever be used for this one method here.
client := attachPolicyQuietly{
    CreateIAMServiceAccountClient: adapter,
    awsClient:                     r.AWSClient,
}
observer := reporter.NewObserver(roleReporter)
service := &iamserviceaccount.Service{}
result, err := service.CreateIAMServiceAccount(ctx, client, observer, req)
```

This workflow does not have a real non-blocking condition today, so it does
not call `observer.Warn(...)` anywhere, and its `Result` carries no
`Warnings` field yet. That is intentional: the warning side of this
contract is documented above with an illustrative snippet rather than
invented business logic solely to exercise it. The progress side is fully
live: `pkg/iamserviceaccount/create_test.go`'s "progress reporting" tests
assert the exact `Code` and ordering of events, including that a failure
partway through (`AttachRolePolicy` failing) still reports the steps that
already succeeded and nothing past the failure point, which is the concrete
form of "errors never flow through Observer" described above.

## Review Prompts

- Does `Observer` ever need to carry success, failure, or a `Result` field?
  It should not. Those stay the `(Result, error)` return value.
- Does a `Warn` call have a matching entry appended to the workflow's
  `Result`, so `--output json/yaml` is identical whether or not an
  `Observer` was wired up?
- Are `Code` values declared locally in the workflow's own package, not
  added to a central list in `pkg/status`?
- Does the workflow only declare `Observer` as a parameter if it has real
  steps or conditions worth reporting, not out of habit?
- Before adding a new parameter for some other cross-cutting concern: are
  its calls part of the workflow's testable contract, or is it ambient
  infrastructure that belongs on `ctx` instead?
