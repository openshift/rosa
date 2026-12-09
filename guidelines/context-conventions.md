# Context Ownership And Propagation Conventions

## Scope

Use this file when a reusable workflow in the core layer (`pkg/`) performs
I/O, a remote API call, polling, or a retry: anything that can take a
meaningful amount of time or outlive the caller's interest in the result.
It defines where `context.Context` comes from, how it must be propagated,
and the shape a retry or polling loop must take so it stays cancellable. See
[workflow-conventions.md](workflow-conventions.md#workflow-function-signatures)
for the signature convention this extends (`ctx` as every workflow
function's first parameter), [ARCHITECTURE.md](ARCHITECTURE.md#boundary-rules)
for the CLI/core layer split this sits inside, and
[progress-warning-contracts.md](progress-warning-contracts.md#the-rule-for-future-cross-cutting-concerns)
for the "does this deserve its own parameter, or does it ride on `ctx`" test
this document is the other half of.

## Ownership

For commands wired through `rosa.DefaultRunner`, `ctx` has exactly one
root. `rosa.DefaultRunner` (`pkg/rosa/runner.go`) creates it once, with
`context.Background()`, at the top of every such command invocation:

```go
// pkg/rosa/runner.go
func DefaultRunner(visitor RuntimeVisitor, runner CommandRunner) func(command *cobra.Command, args []string) {
    return func(command *cobra.Command, args []string) {
        ctx := context.Background()
        r := NewRuntime()
        defer r.Cleanup()
        ctx = r.AttachLogger(ctx, command.CommandPath())

        if visitor != nil {
            visitor(ctx, r, command, args)
        }

        if err := runner(ctx, r, command, args); err != nil {
            r.Reporter.Errorf("%s", err)
            os.Exit(1)
        }
    }
}
```

Everything below `DefaultRunner` (the CLI-layer `runner`, the `pkg/`
workflow it calls, that workflow's client interface, and whatever that
client calls in `internal/core/`) is supposed to receive this same `ctx`
as a parameter, all the way down. `context.Background()` has exactly one
correct call site in the whole request lifecycle: the entrypoint that has
no caller to inherit a context from. See
[structured-logging.md](structured-logging.md#propagation-without-global-cli-coupling)
for why this same `ctx` is also how a workflow's structured logger is
threaded down, using `pkg/log.WithLogger`/`FromContext` rather than a
second parameter.

Not every command honors this yet. `cmd/create/network` is wired through
`DefaultRunner` like any other command, so a `ctx` exists there, but its
runner calls `pkg/network.Service.CreateStack` without a `ctx` parameter
at all, and that workflow uses `context.TODO()` for its AWS calls
internally, the same [pkg/network Known Debt](#known-debt-not-addressed-by-this-document)
as the rest of that package.

A handful of legacy entrypoints predate this convention and do not go
through `DefaultRunner` at all. `cmd/verify/oc` (`Run: run`) is one: it
calls `cmd.Context()` directly, falling back to `context.Background()`
only if `cmd` is `nil`, so it never receives the logger `AttachLogger`
attaches. Treat commands like this as the same kind of pre-existing gap
[Known Debt](#known-debt-not-addressed-by-this-document) documents below,
not a second valid root for new code.

## Propagation: Pass It Down, Never Replace It

A function that accepts `ctx` must pass that same `ctx` (or a child derived
from it with `context.WithCancel`, `context.WithTimeout`, or
`context.WithValue`) into every downstream call capable of taking one: SDK
calls, nested workflow calls, waits. A workflow must never swap in
`context.Background()` or `context.TODO()` partway through to sidestep a
caller's cancellation or deadline. Doing so silently breaks the one property
callers rely on: canceling (or timing out) the context they passed in stops
the work. A workflow that manufactures its own root context makes that
promise false for everything downstream of the substitution, even though
the function's signature still claims to accept `ctx` from its caller.

This is a stricter reading of the same principle
[workflow-conventions.md](workflow-conventions.md#request-types) already
applies to Request fields: a Request carries resolved domain values the
caller supplied, and a workflow must use them as given rather than silently
recomputing or discarding them. `ctx` is not a Request field, but the same
"use what the caller gave you" rule applies to it.

## Retry And Polling Loops Must Select On `ctx.Done()`

A loop that waits between attempts (polling a CloudFormation stack status,
backing off before a retry, waiting for an eventually-consistent AWS read)
must race its wait against `ctx.Done()`, not block on a bare `time.Sleep`:

```go
// pkg/spotterminationqueue/service.go
select {
case <-ctx.Done():
    return ctx.Err()
case <-time.After(5 * time.Second):
}
```

A bare `time.Sleep(interval)` blocks for its full duration regardless of
cancellation: a caller that cancels `ctx` or whose deadline expires still
has to wait out the sleep before the loop notices. The `select` form reacts
immediately: whichever case is ready first wins, so a cancellation that
happens while the loop is waiting is observed the moment it happens rather
than on the loop's own schedule. Propagate the same `ctx` into the call made
at the top of each iteration too (in the example above,
`awsClient.GetCFStack(ctx, stackName)`), not just into the `select`, so an
already-canceled or already-expired context also short-circuits the
in-flight call itself rather than only the wait between attempts.

## Context Values Are Not A Parameter Substitute

[progress-warning-contracts.md's cross-cutting-concern
test](progress-warning-contracts.md#the-rule-for-future-cross-cutting-concerns)
already draws this line for `Observer`: a collaborator whose calls are part
of a workflow's observable, testable contract earns an explicit parameter;
everything else can ride on `ctx`. The same test applies to `context.Value`
specifically, in one direction only: `ctx.Value` may carry ambient
infrastructure a function works correctly without, never domain data a
Request field or client parameter should carry instead.

`pkg/log.FromContext(ctx)` is the one legitimate example today: a missing
logger degrades to `slog.DiscardHandler` (see `pkg/log.FromContext`'s
`discard` fallback), so a workflow that never received a logger on `ctx`
still produces the same result, just without diagnostic output. That
fallback is what makes it ambient rather than a required input: no test
needs to assert "the logger was present" as a correctness condition, only
optionally as a diagnostic-output assertion.

A cluster ID, feature flag, dry-run flag, or any other value a workflow's
behavior actually depends on must be an explicit Request field or client
parameter, never something read off `ctx.Value`. The test to apply: if the
value's absence would silently change what the function does (not just
whether it logs or traces), it belongs in the signature, not on `ctx`.

## Representative Workflow: `spotterminationqueue.CreateQueue`

`pkg/spotterminationqueue/service.go`'s `Service.CreateQueue` demonstrates
every rule above for its CloudFormation calls, in a real, already-shipped
workflow:

```go
func (s *service) CreateQueue(ctx context.Context, input CreateInput) (*Result, error) {
    // ...
    _, err := s.awsClient.CreateStackWithParamsTags(ctx, cloudFormationTemplate, spec.StackName, stackParams, map[string]string{})
    // ...
    err = waitForStackCreateComplete(ctx, s.awsClient, spec.StackName)
    // ...
    describe, err := s.awsClient.GetCFStack(ctx, spec.StackName)
    // ...
}
```

`ctx` enters as the first parameter and is the same value passed to every
`awsClient` call that accepts one; nothing inside `CreateQueue` or
`waitForStackCreateComplete` creates a new root. `waitForStackCreateComplete`
is the polling loop: each iteration calls `awsClient.GetCFStack(ctx,
stackName)` with the caller's `ctx`, checks the stack's status, and
otherwise selects between `ctx.Done()` and a five-second poll interval
exactly as shown above.

One call earlier in `CreateQueue`, not shown above, is the exception:
`s.awsClient.GetRoleByARN(input.NodePoolManagementRoleArn)` validates the
node pool management role before the stack is created, and its signature
takes no `ctx` at all. It resolves to `pkg/aws.awsClient.GetRoleByName`,
which calls `iamClient.GetRole` with `context.Background()`, the same
already-documented [pkg/aws Known Debt](#known-debt-not-addressed-by-this-document)
as the `pkg/aws` calls that construct their own background context instead
of accepting one, not every AWS SDK call in that package: `GetCFStack`
above is the counter-example, accepting `ctx` and passing it straight into
`DescribeStacks`. A caller canceling `ctx` during the `GetRoleByARN`
validation step does not stop it; cancellation only takes effect once
control reaches the CloudFormation create/poll/describe calls shown above.

`pkg/spotterminationqueue/service_test.go` has two tests proving the
CloudFormation portion is not just the shape of the code but its actual
behavior, each configuring a fake AWS client that always reports a
non-terminal stack status so the loop would otherwise keep polling every
five seconds. "stops polling promptly when the caller's context is
canceled" cancels the context passed to `CreateQueue` before the call even
starts, and asserts the call returns almost instantly with an error
satisfying `errors.Is(err, context.Canceled)`. On its own this test cannot
tell a real `select{ctx.Done(), time.After}` loop apart from a weaker one
that only checks `ctx.Err()` once per iteration before sleeping: both
return immediately when `ctx` is already canceled going in.

"stops polling promptly when the caller's context is canceled mid-poll"
closes that gap: it starts `CreateQueue` on a live context and cancels
from a hook on the fake client's `GetCFStack`, so cancellation lands right
after a real poll iteration has happened but before the loop reaches its
wait, deterministically, with no fixed delay to guess at. It then asserts
the call still returns well under the five-second interval. Only the
`select` form reacts to a cancellation that arrives while it is waiting;
a loop that checked `ctx.Err()` only at the top of each iteration would
pass the pre-canceled test but fail this one, sleeping out the rest of the
interval before it next checks.

A loop using a bare `time.Sleep` in place of the `select` shown above,
with no `ctx.Done()` check anywhere, would eventually fail both tests, but
slowly and for a different reason than their elapsed-time assertions: the
canceled `ctx` is never observed, so the loop keeps re-checking the fake
client's non-terminal status every five seconds until
`waitForStackCreateComplete`'s own ten-minute deadline elapses and it
returns a plain timeout error instead of `context.Canceled`. The
`errors.Is(err, context.Canceled)` assertion in each test catches that
mismatch, assuming the test suite's own timeout doesn't stop it first,
long before either elapsed-time assertion is ever reached.

## Known Debt (Not Addressed By This Document)

These pre-date the Request/Result workflow shape this document assumes and
are not fixed here, matching the incremental, package-by-package posture
[structured-logging.md's migration path](structured-logging.md#migration-path-for-existing-reporter-usage)
already takes for the equivalent reporter-to-log migration:

- `pkg/aws` (future `internal/core/aws`, per
  [pkg-architecture.md](refactor/pkg-architecture.md); that target path
  doesn't exist yet) constructs `context.Background()`/`context.TODO()`
  internally at nearly every AWS SDK call site, across effectively the
  whole package (`client.go`, `sts.go`, `policies.go`, `idps.go`,
  `cloudformation.go`, `permissions.go`, `policy_document.go`,
  `helpers.go`, `quota.go`, and others), instead of accepting a
  caller-supplied `ctx`. It is classified "Needs split" there, the same
  package already flagged for mixing CLI and core concerns; closing the
  `ctx` gap is part of that larger split, not a separate effort.
- `pkg/ocm` (future `internal/core/ocm`, same source) has the same gap and
  the same "Needs split" classification: `client.go`'s connection
  bootstrap and `KeepTokensAlive` log through a `context.TODO()`-bound
  call with no caller `ctx` in scope.
- `pkg/network` has the same `context.Background()`/`context.TODO()` gap in
  both `network.go` and `helper.go`, despite being classified "Clean" in
  [pkg-architecture.md](refactor/pkg-architecture.md). Unlike `pkg/aws` and
  `pkg/ocm`, closing this is a standalone `ctx`-threading change, not part
  of a larger CLI/core split.
- `pkg/aws/rolebridge.Client` accepts `ctx` but discards it before calling
  the underlying `aws.Client` methods, already documented in
  [structured-logging.md](structured-logging.md#adding-structured-logs-to-a-workflow)
  along with the exact condition that lets `rolebridge` be deleted:
  `EnsureRole`/`AttachRolePolicy` taking `ctx` instead of `reporter.Logger`,
  and `PutRolePolicy` (which takes neither today) taking `ctx` as a newly
  added parameter.
- `pkg/ocm.Client.EnsureNoPendingClusters` and
  `pkg/aws.awsClient.ValidateAccessKeys` are polling/backoff loops that use
  a bare `time.Sleep` with no `ctx` parameter at all, the pattern this
  document says to avoid in [Retry And Polling Loops](#retry-and-polling-loops-must-select-on-ctxdone).
  The obstacle to fixing each differs: `EnsureNoPendingClusters` creates
  its own `reporter.Reporter` on every call and calls `os.Exit` directly
  on error, the kind of CLI-coupling that needs the layer split described
  in [ARCHITECTURE.md's Migration Guidelines](ARCHITECTURE.md#migration-guidelines),
  not a local fix to the loop alone. `ValidateAccessKeys` has no such
  coupling: it only uses a local `logging.NewLogger()` for diagnostic
  output and never calls `os.Exit` or a reporter, so threading a `ctx`
  through it and racing its backoff against `ctx.Done()` is a
  self-contained change.
- `pkg/ocm.Client.PollInstallLogs`/`PollUninstallLogs`
  (`logs.go`) and `PollKubeconfig` (`break_glass_credential.go`) are polling
  loops that do select on a `ctx`, but each derives that `ctx` from
  `context.WithTimeout(context.Background(), ...)` rather than from a
  caller-supplied `ctx`. `PollKubeconfig`'s timeout is a caller parameter
  (`timeout time.Duration`); `PollInstallLogs`/`PollUninstallLogs` hard-code
  theirs to `time.Hour`. Either way, the parent is always
  `context.Background()`, so an external cancellation never reaches any of
  the three regardless of how the timeout duration itself is configured.
- `cmd/verify/oc` (`Run: run`, not `rosa.DefaultRunner`) gets its root
  `ctx` from `cmd.Context()` directly, bypassing `rosa.DefaultRunner` and
  the structured logger `AttachLogger` attaches there. Converting it means
  moving it onto the `DefaultRunner` convention, not a local `ctx` fix.

Convert one of these when the surrounding function is already being
modified for other reasons, not as a standalone sweep.

## Review Prompts

- Does the workflow function accept `ctx context.Context` as its first
  parameter, per
  [workflow-conventions.md](workflow-conventions.md#workflow-function-signatures)?
- Is the same `ctx` (or a `context.With*`-derived child) passed to every
  downstream call that accepts one, with no internal
  `context.Background()`/`context.TODO()` replacing it?
- Does every retry or polling loop `select` on `ctx.Done()` against its wait
  timer, returning `ctx.Err()` on cancellation, instead of blocking on a
  bare `time.Sleep`?
- Is anything read from `ctx.Value` ambient infrastructure the function
  degrades gracefully without (like the `pkg/log` logger), rather than
  domain data that changes behavior and belongs in the Request or a client
  parameter instead?
- For a new polling or retry workflow: does a test cancel the context and
  assert the function returns promptly with an error satisfying
  `errors.Is(err, context.Canceled)`, the way `spotterminationqueue`'s
  cancellation tests do? Cover both cases, not just one: canceling before
  the call starts (cheap, deterministic, but can't distinguish a real
  `select` loop from one that only checks `ctx.Err()` once per iteration),
  and canceling right at the wait boundary, from a hook that fires on a
  real call the loop makes rather than a fixed delay (the case that
  actually exercises the `select`).
