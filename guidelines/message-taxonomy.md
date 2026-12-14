# Message And Output Taxonomy

## Scope

Use this file when deciding where a piece of output belongs: what a user
sees while a command runs, what a script or `--output json/yaml` consumer
receives, what goes to a log, and which layer is allowed to produce each
one. It names the categories the rest of the guidelines already imply:
[error-conventions.md](error-conventions.md) and
[workflow-conventions.md](workflow-conventions.md) each describe part of
this picture, and this document gives them one shared vocabulary. See
[ARCHITECTURE.md](ARCHITECTURE.md) for the CLI/core layer split this
taxonomy assumes, and [structured-logging.md](structured-logging.md) for
the `pkg/log` mechanism behind the Diagnostic logging category below.

## Principle

Every message a command produces belongs to exactly one of the categories
below, and each category has exactly one owning layer:

- **The core layer (`pkg/`) never produces user-facing output.** It returns
  data and errors (see [ARCHITECTURE.md](ARCHITECTURE.md#boundary-rules)). A
  workflow function cannot call `reporter.Infof`, decide which stream a
  message goes to, or otherwise decide what the user sees. It may construct
  the `Message` string on a `ProgressEvent`/`Warning` it hands to
  `status.Observer` (see
  [progress-warning-contracts.md](progress-warning-contracts.md)): that
  string becomes user-facing output only once the CLI layer renders it, so
  the workflow itself still never produces output or touches a stream. The
  other exceptions are the two core-layer diagnostic logging mechanisms:
  `pkg/log`, which a workflow may call directly, and `pkg/logging`, which
  `pkg/aws`, `pkg/ocm`, and `pkg/version` already construct directly to
  configure SDK client loggers. None of these three carries presentation
  concerns or decides what the user sees (see
  [Diagnostic logging](#diagnostic-logging) below).
- **The CLI layer (`cmd/`, and `pkg/reporter`/`pkg/output`/`pkg/interactive`
  today, moving to `internal/cli/`) owns every other category below.** It
  decides what the person running the command sees, what a script sees,
  and what `reporter.Debugf` captures for diagnostic logging's CLI-layer
  half.

`pkg/reporter`, `pkg/output`, and `pkg/interactive` physically live under
`pkg/` today, but they are CLI-layer packages, not core-layer packages.
See [ARCHITECTURE.md's current-state note](ARCHITECTURE.md#high-level-shape-current-state).
Their location does not change their ownership. A new workflow must still
treat them as off-limits imports per
[ARCHITECTURE.md's prohibited-imports list](ARCHITECTURE.md#import-direction).

## The Categories

| Category | Produced by | Mechanism | Stream | Returned, emitted, logged, or rendered? |
|----------|-------------|-----------|--------|------------------------------------------|
| Progress | CLI layer, or core layer via `status.Observer` rendered by the CLI layer | `reporter.Infof` | stdout, when rendered | Emitted through the `reporter.Logger` interface, during the operation, but only when the `Observer` in use renders it: `status.Discard`, or an `Observer` built on a `discardReporter{}`-backed reporter (see the worked example's `--output json/yaml` handling), means the event reaches no stream at all |
| Final result (success message) | CLI layer | `reporter.Infof`, reading a workflow's `Result` | stdout | Emitted through `reporter.Logger`, once, after the workflow returns |
| Warning | CLI layer, or core layer via `status.Observer` rendered by the CLI layer | `reporter.Warnf` | stderr, when rendered | Emitted through `reporter.Logger`, auto-reformatted as JSON under `--output json/yaml` when that reporter is `StructuredReporter`-wrapped, but only when the `Observer` in use renders it: `status.Discard`, or an `Observer` built on a `discardReporter{}`-backed reporter, means the event reaches no stream at all. `Result.Warnings` ([workflow-conventions.md](workflow-conventions.md#what-a-result-contains)) stays the machine-readable source regardless |
| Error | Core layer returns it, CLI layer presents it | `error` return value → `reporter.Errorf` | stderr | **Returned** by the core layer, **emitted** by the CLI layer, and terminates the process |
| Diagnostic logging | CLI layer (`reporter.Debugf`) and core layer (`pkg/log` for structured diagnostics, `pkg/logging` for SDK wire-level only) | `reporter.Debugf`, `pkg/log`'s `slog.Logger`, and `pkg/logging`'s `logrus` loggers | stdout (`Debugf`) / stderr (`pkg/log`) / logger-specific (SDK adapters) | **Logged**, gated by `--debug`, never part of the command's output contract |
| Machine-readable result | CLI layer | `output.Print(resource)` | stdout | **Rendered** from the workflow's `Result`/domain type, never from a `reporter` string |
| Interactive input | CLI layer | `pkg/interactive`, `pkg/interactive/confirm` | stdin/stdout | Solicited rather than produced; `confirm.Prompt` is gated by `--yes`/`-y`, but `interactive.Get*` prompting depends on whether the caller checks `--interactive`/`-i` at all |

The core layer's participation is not limited to the Error and Diagnostic
logging rows. It returns the `error` value that Error starts from, it may
emit `pkg/log` records directly for Diagnostic logging, since those carry
no presentation concerns, and it constructs the `ProgressEvent`/`Warning`
value itself, including `Message`, when a workflow reports through
`status.Observer` for Progress and Warning (see
[progress-warning-contracts.md](progress-warning-contracts.md)). What the
core layer never does, for any category, is decide how a value is rendered
or written: turning `Message` into `reporter.Infof`/`Warnf` text, choosing
stdout versus stderr, and emitting it are entirely the CLI layer's job, the
same as building and emitting every other category from the `Result`/domain
type a workflow returned
(see [workflow-conventions.md#result-types](workflow-conventions.md#result-types)).

### Progress

A progress message tells the person watching the terminal that the
operation is still running: it announces something in-flight, not a
finished outcome. It uses `reporter.Infof`, usually inside a loop or before
a wait:

```go
// pkg/ocm/clusters.go
reporter.Infof("Waiting for cluster '%s' with the same creator ARN to start installing",
    pendingCluster.ID())
time.Sleep(30 * time.Second)
```

Both examples in this section are legacy violations of the Principle
above, not a pattern to copy into new code. The call above lives in
`EnsureNoPendingClusters`, a core-layer (`pkg/ocm`) function that
constructs its own `reporter.Logger` (`reporter := rprtr.CreateReporter()`)
and calls `os.Exit(1)` directly, in addition to the `Infof` call shown. See
[pkg-architecture.md's split-work
entry](refactor/pkg-architecture.md#split-work-required) for the full
catalog of `pkg/ocm`'s CLI leakage. A new progress message belongs in
`cmd/`, reading from a `Result`/callback the core layer returned, not
inside a `pkg/ocm` function that talks to the terminal itself.

`pkg/helper/helpers.go`'s `DisplaySpinnerWithDelay` pairs a progress
message with a terminal-only spinner, and is the same kind of violation;
see [pkg-architecture.md's split-work
entry](refactor/pkg-architecture.md#split-work-required) for `pkg/helper`'s
full classification:

```go
func DisplaySpinnerWithDelay(reporter reporter.Logger, infoMessage string, delay time.Duration) {
    if reporter.IsTerminal() {
        spin := spinner.New(spinner.CharSets[9], 100*time.Millisecond)
        reporter.Infof(infoMessage)
        spin.Start()
        time.Sleep(delay)
        spin.Stop()
    } else {
        time.Sleep(delay)
    }
}
```

The `Infof` call sits inside the same `IsTerminal()` branch as the spinner,
not outside it: on a piped or redirected stdout, `DisplaySpinnerWithDelay`
emits neither the spinner animation nor the message, it only sleeps. That
differs from a plain, unguarded `reporter.Infof` progress call like the one
above, which fires on every invocation regardless of `IsTerminal()`. See
[Interactive And Non-Interactive Execution](#interactive-and-non-interactive-execution)
below for how that split plays out across different call sites.

`pkg/ocm/clusters.go`'s `reporter.Infof` call above runs from the core
layer, calling a CLI-only package directly, a legacy violation of
[ARCHITECTURE.md's boundary rules](ARCHITECTURE.md#boundary-rules) that new
code must not repeat. A workflow that needs to report progress today
reports it through `status.Observer` instead, which the CLI layer renders
as `reporter.Infof` without the workflow ever touching `reporter`. See
[progress-warning-contracts.md](progress-warning-contracts.md) for the full
contract and `pkg/iamserviceaccount/create.go` for a workflow that does
this.

### Final result (success message)

A final message announces that the operation is done, usually built from
fields on the workflow's `Result`. It is the one-shot counterpart to a
progress message's repeated or in-flight updates:

```go
// cmd/create/cluster/cmd.go
if !output.HasFlag() || r.Reporter.IsTerminal() {
    r.Reporter.Infof("Cluster '%s' has been created.", clusterName)
    r.Reporter.Infof(
        "Once the cluster is installed you will need to add an Identity Provider " +
            "before you can login into the cluster. See 'rosa create idp --help' " +
            "for more information.")
}
```

```go
// cmd/create/iamserviceaccount/cmd.go
result, err := service.CreateIAMServiceAccount(ctx, client, observer, req)
if err != nil {
    return err
}
r.Reporter.Infof("Created IAM role '%s' with ARN '%s' using OIDC '%s'",
    result.RoleName, result.RoleARN, oidcProviderARN)
```

A progress message can repeat, race against a timer, or interleave with a
spinner. A final message, when it fires, fires once rather than repeating,
after the workflow call returns successfully, and reads fields off the
returned `Result` rather than off the loop's local state (`oidcProviderARN`
above is the exception that proves the rule: CLI-resolved local state
mixed into an otherwise `Result`-driven call, which doesn't change the
category, since timing decides it, not argument source). Whether it fires
at all for a given invocation can still be conditional, see
[Machine-Readable Output Is Not Built From Console
Messages](#machine-readable-output-is-not-built-from-console-messages) and
the [worked example](#worked-example-iamserviceaccount-create) below for
cases where a guard skips it entirely. Progress and final messages are both
`reporter.Infof`, so the distinction is structural (when it fires, and
whether it reads a finished `Result`), not mechanical: there is no
separate "final" method on `reporter.Logger`. Reviewers should be able to
point at the `Result`/domain value a final message reads from. A progress
message typically has none.

### Warning

A warning is a non-blocking advisory: execution continues past it. It uses
`reporter.Warnf`, which writes to stderr and does not return an `error`:

```go
// cmd/create/accountroles/creators.go
r.Reporter.Warnf("If policies created are not attached, or are missing, try re-running "+
    "\"rosa create account-roles\" with \"%s\"", forcePolicyCreationFlag)
```

The call site keeps going (it calls `EnsurePolicy` immediately afterward).
This is what separates a warning from an error below: a warning has no
return value for the caller to act on, so nothing in the language forces
the caller to stop.

The core layer must not call `reporter.Warnf`. If a workflow needs to
surface a non-blocking condition, it returns structured data on its
`Result` ([workflow-conventions.md's `Warning` struct](workflow-conventions.md#what-a-result-contains))
and must also report it in real time through `status.Observer`'s
`Warn` method, which the CLI layer renders as `reporter.Warnf`. See
[progress-warning-contracts.md](progress-warning-contracts.md) for why both
are required together, not one or the other.

### Error

An error is a terminal failure for the operation. The core layer **returns**
it. Only the CLI layer decides how to present it and whether to exit. The
canonical translation point is `rosa.DefaultRunner`:

```go
// pkg/rosa/runner.go
if err := runner(ctx, r, command, args); err != nil {
    r.Reporter.Errorf("%s", err)
    os.Exit(1)
}
```

`reporter.Errorf` both writes to stderr and returns an `error` of its own,
which is why it reads as a single call at legacy call sites that still
build their own exit path (`r.Reporter.Errorf(...); os.Exit(1)`, as seen in
`pkg/rosa/runtime.go`). New code should return the error and let
`DefaultRunner` perform that translation, per
[error-conventions.md](error-conventions.md#the-defaultrunner-pattern)
rather than calling `reporter.Errorf` and `os.Exit` directly.

Errors differ from warnings and diagnostic logs on one axis each:

- **Error versus warning**: an error stops the operation (a returned `error`
  the caller must handle). A warning does not (`Warnf` has no return
  value and the caller already decided to continue).
- **Error versus diagnostic log**: an error is always user-facing. The
  person running the command needs to know their operation failed. A
  diagnostic log entry is not part of the command's output contract at
  all. See [Diagnostic logging](#diagnostic-logging) below.

### Diagnostic logging

Diagnostic logging is internal detail: useful for troubleshooting, not
addressed to the person running the command. It is never part of a
command's output contract: it does not appear in `--output json/yaml`
payloads, and its presence or absence never changes a command's exit code
or displayed result. That guarantee is about payload shape and exit-code
stability, not stream isolation: `reporter.Debugf` still shares stdout
with `--output json/yaml`'s payload, see
[Warnings Are Distinguishable From Errors And Diagnostic Logs](#warnings-are-distinguishable-from-errors-and-diagnostic-logs)
for why the two should never be combined in a script. Today this takes
three forms, gated by `--debug` (`debug.Enabled()`) with one exception
detailed below:

```go
// pkg/reporter/reporter.go
func (r *Object) Debugf(format string, args ...any) {
    if !debug.Enabled() {
        return
    }
    r.Infof(format, args...)
}
```

```go
// pkg/iamserviceaccount/create.go: core layer, structured
logger := log.FromContext(ctx)
logger.InfoContext(ctx, "ensured IAM role", "role", roleName, "roleArn", roleARN)
```

```go
// pkg/logging/logger.go
func NewLogger() (result *logrus.Logger) {
    result = logrus.New()
    result.SetFormatter(&logrus.TextFormatter{...})
    if debug.Enabled() {
        result.SetLevel(logrus.DebugLevel)
    }
    return result
}
```

`reporter.Debugf` writes plain text to stdout like `Infof`, just gated by
`--debug`. `pkg/log` is the structured, context-propagated counterpart for
workflow business logic: unlike `reporter`, it carries no CLI presentation
concerns, so a `pkg/` workflow may import it directly, writing structured
key/value records to stderr under `--debug` and to `io.Discard` otherwise.
`pkg/logging`'s `logrus`-based loggers feed the OCM and AWS SDK clients
their own wire-level debug output (`pkg/logging/ocm_logger.go`,
`pkg/logging/aws_logger.go`). They share this category's two defining
properties, not part of the output contract and mostly debug-gated, but
exist to let the SDKs log, not to let ROSA code log. "Mostly" matters for
`OCMLogger`: its `Debug`/`Info`/`Warn` methods route through
`logrus.Debugf`, so those only print when `--debug` raises the logger to
`DebugLevel`, but `Error`/`Fatal` route through `logrus.Errorf`, which
prints at the logger's default `InfoLevel` too, regardless of `--debug`.

```go
// pkg/logging/ocm_logger.go
func (l *OCMLogger) Debug(ctx context.Context, format string, args ...interface{}) {
    l.logger.Debugf(format, args...)
}

func (l *OCMLogger) Error(ctx context.Context, format string, args ...interface{}) {
    l.logger.Errorf(format, args...)
}
```

These three mechanisms sit in different layers. `reporter` (including
`Debugf`) is CLI-only and a prohibited import for `pkg/`
(see [ARCHITECTURE.md](ARCHITECTURE.md#import-direction)): a workflow
function must never call it. `pkg/log` and `pkg/logging`, by contrast, are
core-layer code. [pkg-architecture.md](refactor/pkg-architecture.md)
classifies `pkg/logging` as `internal/core/rosalog`, and `pkg/aws`,
`pkg/ocm`, and `pkg/version` already call
`logging.NewLogger()`/`logging.NewOCMLogger()` directly today to configure
SDK client loggers. It is not, however, a general-purpose diagnostic
logging facility for workflow business logic: it hands back a
`*logrus.Logger` meant for an SDK client builder, not a per-call logger
with contextual fields a workflow would reach for to record, say, "ensured
IAM role 'x' with ARN 'y'". `pkg/log` is that general-purpose facility: a
workflow retrieves it from `ctx` via `log.FromContext` rather than
constructing or receiving one. See
[structured-logging.md](structured-logging.md) for the full `pkg/log`
design, the `reporter`/`pkg/log` ownership split, and the
[migration path](structured-logging.md#migration-path-for-existing-reporter-usage)
off the `reporter.Logger` parameters some `pkg/` packages still take today.

### Machine-readable result

Structured output is a different code path from everything above it, not a
reformatting of it. `output.Print` takes the workflow's `Result` or domain
type directly and marshals it to JSON or YAML:

```go
// pkg/output/output.go
func Print(resource interface{}) error {
    var b bytes.Buffer
    switch reflect.TypeOf(resource).String() {
    case "*v1.Cluster":
        if cluster, ok := resource.(*cmv1.Cluster); ok {
            cmv1.MarshalCluster(cluster, &b)
        }
    // ...
    default:
        if err := defaultEncode(resource, &b); err != nil {
            return err
        }
    }
    // ...
    str, err := parseResource(b)
    fmt.Print(str)
    return nil
}
```

See [Machine-Readable Output Is Not Built From Console
Messages](#machine-readable-output-is-not-built-from-console-messages) for
why this must stay a separate path rather than a serialization of
`reporter` strings.

### Interactive input

`pkg/interactive` (prompts, `GetString`/`GetBool`/etc.) and
`pkg/interactive/confirm` (`--yes`/`-y` confirmation prompts) solicit input
rather than produce it, but they are part of the same CLI-only ownership
rule: the core layer must never read `interactive.Enabled()` or call
`confirm.Prompt` (see [ARCHITECTURE.md's boundary
rules](ARCHITECTURE.md#boundary-rules)). `confirm.Prompt` is gated by
`--yes`/`-y` at every call site, but `--interactive`/`-i` only gates an
`interactive.Get*` call where the caller explicitly checks
`interactive.Enabled()` first; a caller that skips that check prompts
unconditionally, as `cmd/login/cmd.go` does for a missing token. See
[Interactive And Non-Interactive Execution](#interactive-and-non-interactive-execution)
for how `-i` and `-y` interact with the rest of the taxonomy.

## Progress Messages Are Distinguishable From Final Results

The distinction is structural, not a different reporter method:

- A **progress** message fires during the operation, potentially more than
  once (inside a polling loop, before a spinner), and does not depend on a
  finished `Result`.
- A **final result** message, when execution reaches it, fires once per
  invocation rather than repeating, and is built from fields on the
  returned `Result` or domain value. Reaching it at all can be conditional:
  a guard like `output.HasFlag()` or a check on a `Result` field can skip
  it for a given invocation, the way each of
  `cmd/create/iamserviceaccount/cmd.go`'s two final messages is (see the
  [worked example](#worked-example-iamserviceaccount-create) below).

A reviewer can check this by asking: does this `Infof` call read from a
value the workflow just returned, or from state local to a loop that
hasn't finished yet? `cmd/create/iamserviceaccount/cmd.go`'s two `Infof`
calls both read `result.RoleName`/`result.InlinePolicyName` after
`service.CreateIAMServiceAccount` returns. They are final messages, with
no progress message in that command today.

## Warnings Are Distinguishable From Errors And Diagnostic Logs

Three different questions separate these three categories. A message
belongs to whichever category answers "yes" to its question:

1. **Does it stop the operation?** Yes → [Error](#error). No → continue to
   the next question. An error is a returned `error`. A warning is not.
2. **Is it addressed to the person running the command, or is it internal
   detail for troubleshooting?** Addressed to the user →
   [Warning](#warning). Internal detail → [Diagnostic
   logging](#diagnostic-logging).
3. A warning is visible by default (stderr, always on). A diagnostic log
   is visible only under `--debug`. If removing `--debug` would hide the
   message and nobody would notice during normal use, it is diagnostic,
   not a warning.

Mechanically: `Warnf` and `Errorf` both write to stderr, but only `Errorf`
returns an `error` the caller must handle, and only `Warnf`/`Errorf` get
the automatic JSON reformatting under `--output json/yaml`, and only when
called through a `StructuredReporter`-wrapped reporter (see
[output.StructuredReporter](#machine-readable-output-is-not-built-from-console-messages)).
`Runtime.Reporter` is always wrapped this way, via `NewRuntime()`, but a
core-layer legacy call site that constructs its own `reporter.Object`
directly bypasses the wrapper entirely: `EnsureNoPendingClusters` (see
[Progress](#progress) above) builds one with `rprtr.CreateReporter()`, so
its `Errorf` call stays plain text to stderr even when `rosa create
cluster --output json` is running. A script cannot assume every error from
every command is JSON just because `--output json` was passed.
`Debugf` never gets that treatment: `StructuredReporter.Debugf` delegates
to the plain reporter unconditionally, so with `--debug` set, `Debugf`
still writes plain text to stdout even under `--output json/yaml`, where
it can appear interleaved with the structured payload rather than folded
into it. `--debug` is the only gate on `Debugf`; `--output json/yaml` is
not one.

Combining the two in a script is therefore unsafe, not merely untidy: any
`reporter.Debugf` call reached during that invocation lands plain text on
the same stdout stream a script expects to hold only the JSON/YAML result,
uninterleaved and unfiltered, which can break parsing outright. `pkg/log`'s
structured records are not part of this risk, since they go to stderr. Never
combine `--debug` with `--output json/yaml` in a script or CI job that
parses stdout; reach for `--debug` only in interactive troubleshooting.

Avoiding `--debug` narrows the risk, it doesn't remove it: `reporter.Infof`
is no more output-mode-aware than `Debugf` is. An unguarded progress or
final-result call (see [Progress](#progress) above; `pkg/ocm/clusters.go`'s
`EnsureNoPendingClusters` is one) can land on stdout under `--output
json/yaml` too, unless that specific command's own code guards the call
with `output.HasFlag()` itself, and not every command does. A script must
verify the exact command it calls suppresses every `Infof` under
`--output`, not assume `--output json/yaml` alone guarantees parseable
stdout.

## Machine-Readable Output Is Not Built From Console Messages

`--output json`/`--output yaml` is served by `output.Print`, which
marshals the workflow's `Result` or domain type directly, never by
capturing or re-parsing `reporter.Infof`/`Warnf`/`Errorf` text. The two
code paths are kept separate at the command level:

```go
// pattern used throughout cmd/describe/... and cmd/list/...
if output.HasFlag() {
    f, err := formatCluster(cluster, scheduledUpgrade, upgradeState, displayName, migrations)
    if err != nil {
        return err
    }
    return output.Print(f)
}
// else: build a human-readable table and print it
```

Warnings and errors are the one place the two paths do automatically
converge, through `output.StructuredReporter`, not because JSON output is
built from console text, but because both representations are derived
from the same underlying `error`/message at the point it is reported:

```go
// pkg/output/reporter.go
func (r *StructuredReporter) Errorf(format string, args ...any) error {
    err := fmt.Errorf(format, args...)
    if !PrintError(err) {
        return r.inner.Errorf(format, args...)
    }
    return err
}
```

`PrintError`/`PrintWarn` (`pkg/output/output.go`) check
`output.IsStructuredOutput()` first. When it's set, they print
`{"error": "..."}`/`{"warning": "..."}` to stderr and the plain text form
(`ERR: `/`WARN: `, or the colored `E:`/`W:` short form when
`color.UseColor()` is true) is suppressed. `Infof`/`Debugf` are never
restructured this way: progress, final, and diagnostic messages have no
JSON form at all, by design, since `--output json/yaml` describes the
*result*, not the narration around it. A command must never derive its
`--output json/yaml` payload by scraping or templating `reporter` strings.
It must build the payload from the `Result`/domain type and let
`output.Print` do the serialization.

## Interactive And Non-Interactive Execution

Three independent signals change how these categories behave, and a
command can see any combination of them:

- **`reporter.IsTerminal()`**: is stdout a terminal (not piped or
  redirected)? Different call sites gate different things on it.
  `DisplaySpinnerWithDelay` gates its message and its spinner together: a
  piped invocation gets neither, only the sleep. `cmd/create/cluster/cmd.go`'s
  `!output.HasFlag() || r.Reporter.IsTerminal()` guard is narrower: it
  skips its final messages only when `--output json/yaml` is also set and
  stdout is not a terminal, so a plain piped `rosa create cluster` (no
  `--output` flag) still gets its `Infof` progress/final text.
- **`interactive.Enabled()`** (`--interactive`/`-i`): this is caller-dependent,
  not a blanket rule every prompt respects. A command that gates a field
  behind `interactive.Enabled()` falls back to failing fast when `-i` isn't
  set, since there is no prompt fallback (`pkg/options/iamserviceaccount/describe.go`'s
  pattern below). A command is not required to gate that way: `cmd/login/cmd.go`
  calls `interactive.GetPassword` unconditionally for a missing token, with
  no `interactive.Enabled()` check at all, so it prompts regardless of `-i`.
- **`confirm.Yes()`** (`--yes`/`-y`): does a confirmation prompt
  auto-answer instead of blocking on stdin? `confirm.Prompt` checks `yes`
  before calling `survey.AskOne` at all, so `--yes` is what makes a
  destructive command usable in a script or CI job without a TTY attached.

A plain, unguarded `reporter.Infof`/`Warnf`/`Errorf` call (no `IsTerminal()`
or `output.HasFlag()` check wrapped around it) always fires on its stream
in both terminal and piped execution. `Debugf` behaves the same with
respect to terminal versus piped execution, but is gated internally by
`--debug` regardless (see [Diagnostic logging](#diagnostic-logging)
above): an unguarded `Debugf` call fires in both terminal and piped
execution when `--debug` is set, and not at all when it isn't. A call site
that *is* guarded by `IsTerminal()`/`output.HasFlag()` can be skipped
outright, not just reformatted: `DisplaySpinnerWithDelay`
skips its message whenever stdout is not a terminal, `cmd/create/cluster/cmd.go`
skips its final messages only when `--output json/yaml` is set and stdout
is not a terminal, and `cmd/create/iamserviceaccount/cmd.go` skips its
final messages whenever `--output json/yaml` is set at all, terminal or
not, because that branch returns before reaching them. Non-interactive
execution changes two independent things, not one, gated by two different
flags. First, fail-fast-versus-prompt is per field, not a blanket rule: it
only applies to a value a command explicitly wires behind
`interactive.Enabled()` plus an `interactive.Get*` call
(`pkg/options/iamserviceaccount/describe.go`'s
`validateAndPromptServiceAccountName` prompts when `-i` is set and the
value is missing, then falls through to a plain fail-fast error either
way if it's still empty). A value a command never wires that way, like
every required flag in `cmd/create/iamserviceaccount/cmd.go`, simply fails
fast regardless of `-i`; `-i` never enters into it. Second, and entirely
separately, a confirmation prompt is gated only by `-y`, regardless of
`-i`, and piped stdin is not a supported way to answer it: `confirm.Prompt`
discards `survey.AskOne`'s error, leaving its `response` variable at its
zero value (`false`), but `AskOne` still reads raw bytes from stdin
underneath regardless of whether it's a terminal. If stdin reaches EOF
immediately (closed, or redirected from `/dev/null`), that discarded error
produces a quiet "no". If stdin is a pipe that stays open without
producing input, the same read can block indefinitely instead, same as an
interactive terminal prompt would. A script or CI job that might hit a
confirmation prompt should always pass `--yes` rather than relying on
piped stdin to behave predictably.
When adding a new command, decide explicitly which category each message
belongs to, and whether, and under what exact condition, it should be
gated by `IsTerminal()` or `output.HasFlag()`. Don't assume "it works when
I ran it in my terminal" covers the piped, scripted, and `--output
json/yaml` cases.

### Quick Reference: Category × Gate Matrix

The prose above describes each gate in-depth; this table is a lookup, not
a replacement for it. **(M)** marks behavior inherent to the mechanism
itself, true at every call site with no opt-in or opt-out. **(C)** marks a
guard a specific call site chose to add, which can differ or be absent
elsewhere; the prose above and the [worked
example](#worked-example-iamserviceaccount-create) below name the exact
call sites behind every **(C)** entry.

| Category | Default (terminal, no flags) | `--output json/yaml` | `--debug` | Piped stdout, no `--output` |
|---|---|---|---|---|
| Progress | Prints (M: unguarded `Infof`) | Most progress calls are unguarded and still print, but a call site's own guard can suppress it (C), as seen in `pkg/ocm/helpers.go`'s `ValidateOperatorRolesMatchOidcProvider` (`reporter.IsTerminal() && !output.HasFlag()`) and the worked example's `discardReporter{}` swap for `EnsureRole`/`AttachRolePolicy`'s `Infof` calls | No effect | Prints by default (M); a call site's own guard can skip it entirely, as seen in `DisplaySpinnerWithDelay`'s `IsTerminal()` check (skips spinner and message together) |
| Final result | Prints once (M: unguarded `Infof`) | Skipped (C) whenever a call site's own guard says so, as seen in `iamserviceaccount create` (unconditionally, before reaching it) and `create cluster` (only when also not a terminal) | No effect | Prints by default (M); an `IsTerminal()` guard only skips this combined with `output.HasFlag()`, as seen in `create cluster`'s `!output.HasFlag() \|\| IsTerminal()`, true whenever `--output` is unset regardless of terminal-ness |
| Warning | `WARN: ` text to stderr (M); becomes a colored `W:` prefix only when `color.UseColor()` is true | Reformatted to `{"warning": "..."}` on stderr, but only when the reporter in scope is `StructuredReporter`-wrapped (M for `Runtime.Reporter`, always wrapped via `NewRuntime()`); a raw `reporter.Object` a legacy call site constructs itself, as seen in `EnsureNoPendingClusters` (C), bypasses the wrapper and stays plain text even under `--output json/yaml` | No effect | `color.UseColor()`'s "auto" mode checks `os.Stdout`, not stderr, so piping stdout switches the prefix from colored `W:` to plain `WARN: ` even though `Warnf` itself writes to stderr |
| Error | `ERR: ` text to stderr (M); becomes a colored `E:` prefix only when `color.UseColor()` is true. `Errorf` itself only prints and returns an `error`; exiting is caller behavior, not part of `Errorf` (C: `DefaultRunner` calls `os.Exit(1)` when its `CommandRunner` returns an error; a legacy call site may call `os.Exit(1)` itself instead) | Reformatted to `{"error": "..."}` on stderr under the same `StructuredReporter`-wrapping condition as the Warning row | No effect | Same `color.UseColor()` dependency on `os.Stdout` as the Warning row |
| Diagnostic logging (`reporter.Debugf`) | Nothing: gate is off | Prints plain text to stdout, but only when `--debug` is also set (M: not output-mode-aware, so it doesn't suppress itself under `--output json/yaml`; see [Warnings Are Distinguishable From Errors And Diagnostic Logs](#warnings-are-distinguishable-from-errors-and-diagnostic-logs) for why this must never be combined with script parsing); without `--debug`, nothing prints here either | The only gate: on → stdout, off → nothing | Prints if `--debug` is set, same as default |
| Diagnostic logging (`pkg/log`) | Discarded (`io.Discard`) | Unaffected: stderr under `--debug`, independent of `--output` (M) | The only gate: on → stderr, off → discarded | Unaffected |
| Diagnostic logging (`pkg/logging`, SDK wire dumps) | Mostly gated by `--debug` like the other two forms, except `OCMLogger.Error`/`Fatal` (C), which print at the logger's default `InfoLevel` regardless | Unaffected | The gate for `Debug`/`Info`/`Warn`; no effect on `OCMLogger.Error`/`Fatal`, which print either way | Logger-specific: writes wherever the SDK's logging adapter is configured to write, not a stdout/stderr choice made here |
| Machine-readable result | Not invoked (C: only called inside a command's own `output.HasFlag()` branch) | Marshaled JSON/YAML to stdout (M, once that branch is reached) | No effect on the payload itself, but shares stdout with `reporter.Debugf` if both are active, see the Diagnostic logging row above | Not invoked unless `--output` is set, same as default |
| Interactive input (`interactive.Get*`) | Caller-dependent (C): fails fast when `-i` isn't set only if the command gated that field on `interactive.Enabled()` (`describe iamserviceaccount`); a call with no such gate prompts unconditionally regardless of `-i`, as seen in `cmd/login/cmd.go`'s `GetPassword` | No direct interaction | No effect | Governed by stdin's terminal-ness, not stdout's; piping stdout alone doesn't change this |
| Interactive input (`confirm.Prompt`) | Blocks on stdin unless `-y` is set (M: independent of `-i`) | No direct interaction | No effect | Governed by stdin's terminal-ness, not stdout's; a pipe that never reaches EOF can hang even with stdout piped, see above |

## Worked Example: `iamserviceaccount create`

`pkg/iamserviceaccount/create.go` and `cmd/create/iamserviceaccount/cmd.go`
exercise every CLI-owned category except Warning and Interactive input in
one place, with a clean Request/Result boundary in between. Progress is
exercised through `status.Observer` for every step the new contract covers,
though a second, legacy Progress-category message also reaches the
terminal outside that contract: `EnsureRole`'s own `Infof` call in
`pkg/aws/policies.go`, reached through `rolebridge` before `Observer` is
ever invoked (see the Progress and Machine-readable result bullets below).
Warning and Interactive input are absent because this command has no
natural occasion for them today, not because they were skipped:

```go
// pkg/iamserviceaccount/create.go: core layer, returns data and errors only
func (s *Service) CreateIAMServiceAccount(
    ctx context.Context,
    client CreateIAMServiceAccountClient,
    observer status.Observer,
    req CreateIAMServiceAccountRequest,
) (*CreateIAMServiceAccountResult, error) {
    if err := req.Validate(); err != nil {
        return nil, &rosaerrors.ValidationError{Err: fmt.Errorf("invalid request: %w", err)}
    }
    // ... EnsureRole ...
    observer.Progress(status.ProgressEvent{
        Code:    ProgressRoleEnsured,
        Message: fmt.Sprintf("Ensured IAM role '%s'", roleName),
    })
    // ... AttachRolePolicy / PutRolePolicy, each followed by its own
    // observer.Progress call ...
    return &CreateIAMServiceAccountResult{
        RoleName:           roleName,
        RoleARN:            roleARN,
        AttachedPolicyARNs: req.PolicyARNs,
        InlinePolicyName:   inlinePolicyName,
    }, nil
}
```

```go
// cmd/create/iamserviceaccount/cmd.go: CLI layer, owns every message category
if len(userOptions.ServiceAccountNames) == 0 {
    _ = cmd.Usage()
    return &rosaerrors.ValidationError{ // Error: invocation validation, returned
        Field: "ServiceAccounts", Message: "at least one service account name is required",
    }
}
// ...
// roleReporter is r.Reporter, or a discardReporter{} under --output
// json/yaml, so neither rolebridge's EnsureRole call nor this observer
// can print ahead of the JSON/YAML result below. AttachRolePolicy always
// gets its own discard reporter instead (see client below), regardless of
// output mode, since its message would otherwise duplicate the
// observer.Progress event for the same step.
client := attachPolicyQuietly{
    CreateIAMServiceAccountClient: adapter,
    awsClient:                     r.AWSClient,
}
observer := reporter.NewObserver(roleReporter) // Progress/Warning, rendered as reporter calls
result, err := service.CreateIAMServiceAccount(ctx, client, observer, req)
if err != nil {
    return err // Error: core-layer failure, returned up to DefaultRunner
}

if output.HasFlag() {
    if err := output.Print(result); err != nil { // Machine-readable result
        return fmt.Errorf("failed to print IAM service account result: %w", err)
    }
    return nil
}

r.Reporter.Infof("Created IAM role '%s' with ARN '%s' using OIDC '%s'", // Final result
    result.RoleName, result.RoleARN, oidcProviderARN)
return nil
```

Reading this top to bottom against the taxonomy:

- **Error** (invocation validation): `cmd.go`'s flag checks return
  `&rosaerrors.ValidationError{...}` directly. No `reporter.Errorf` call
  happens in the core or CLI code. `rosa.DefaultRunner` performs the
  `Errorf`+`os.Exit(1)` translation once the `CommandRunner` returns. This
  specific check can't tell "never supplied" apart from "supplied empty":
  `--name=` parses to an empty slice via pflag's `readAsCSV`, identical to
  omitting `--name` entirely, so `len(userOptions.ServiceAccountNames) == 0`
  is true either way and `cmd.Usage()` fires for both, in tension with
  [Showing command usage](error-conventions.md#showing-command-usage)'s
  "only when a required flag was not supplied at all" rule.
  `cmd.Flags().Changed("name")` would distinguish them; this command
  doesn't check that today.
- **Error** (core-layer failure): `service.CreateIAMServiceAccount`
  returns a plain wrapped error (`fmt.Errorf("failed to create role:
  %w", err)`) when `EnsureRole` fails. `cmd.go` returns it unchanged.
- **Progress**: `observer.Progress(...)` fires once per step (role ensured,
  each managed policy attached, inline policy attached), from the core
  layer, without the workflow ever importing `reporter`. `cmd.go` renders
  these as `reporter.Infof` through `reporter.NewObserver`, built from the
  same `roleReporter` (`discardReporter{}` under `--output json/yaml`, as
  described in Machine-readable result below) rather than `r.Reporter`
  directly, so a progress event can't print ahead of a JSON/YAML result
  either. See [progress-warning-contracts.md](progress-warning-contracts.md)
  for the full contract this demonstrates.
- **Final result**: the single `r.Reporter.Infof` call runs only when
  execution reaches it, not unconditionally: `output.HasFlag()` returns
  before it when `--output json/yaml` is set. Even when it isn't, it fires
  once, after `result` is populated, reading fields directly off it,
  distinct from the `observer.Progress` calls that fired earlier, during
  the operation. `cmd.go` used to also announce the attached inline policy
  here, but that duplicated the `ProgressInlinePolicyAttached` event
  `observer.Progress` already renders for the same step, so that second
  call was removed once `Observer` took over as this command's progress
  channel. `cmd.go` itself has no wait-loop progress message of its own
  (the operation completes synchronously with no wait loop), but `Infof`
  calls exist elsewhere in this command path too: see the legacy
  `EnsureRole` call under Machine-readable result below, which reads as a
  progress message when `--output` is unset.
- **Machine-readable result**: `cmd.go` checks `output.HasFlag()` right
  after `result` comes back and, when set, calls `output.Print(result)`
  and returns, skipping the `reporter.Infof` call entirely. No change to
  `CreateIAMServiceAccount` was needed: `CreateIAMServiceAccountResult`
  was already structured enough to marshal directly, once its fields
  carried `json`/`yaml` tags. This is the same `output.HasFlag()`/
  `output.Print(result)` shape `cmd/create/spotterminationqueue/cmd.go`
  uses for its own `Result` type. Skipping the final `Infof` call is not
  sufficient by itself: `EnsureRole` (`pkg/aws/policies.go`) still takes a
  `reporter.Logger` parameter directly and calls `Infof` unconditionally on
  success, reached through `rolebridge` *before* the final
  `output.HasFlag()` branch that picks `output.Print` versus the
  `reporter.Infof` call below it. `cmd.go` checks `output.HasFlag()`
  earlier too, to pick which reporter the `rolebridge` adapter and
  `reporter.NewObserver` share for `EnsureRole`: a `discardReporter{}`
  instead of `r.Reporter` whenever `output.HasFlag()` is true, so neither
  that legacy call path nor an `observer.Progress` call can print plain
  text to stdout ahead of the JSON/YAML result. `AttachRolePolicy` gets its
  own discard reporter unconditionally instead, in every output mode, since
  its own `Infof` call would otherwise duplicate `observer.Progress`'s
  `ProgressPolicyAttached` event for the same step regardless of
  `--output`. Adopting `--output json/yaml` on a command that still routes
  through a legacy `reporter.Logger`-parameter client must account for
  this, not just the command's own `Infof` calls.
- **Warning**: none in this command. `observer.Warn` exists on the
  `Observer` parameter but is never called here, since this workflow has no
  real non-blocking condition today. A real one would need to come back as
  a `status.Warning` on `CreateIAMServiceAccountResult`, per
  [progress-warning-contracts.md](progress-warning-contracts.md), reported
  through `Observer` and appended to `Result` together, not one or the
  other.
- **Interactive input**: also none, though `BuildIamServiceAccountCreateCommandWithOptions`
  registers `--interactive`/`-i` via `interactive.AddModeFlag`/`AddFlag`.
  Not every value here is a required flag: `--role-name` is optional
  (auto-generated for a single service account, required only with more
  than one), `--namespace` defaults to `default`, and the policy
  requirement is satisfied by either a managed policy ARN or an inline
  policy. None of that optionality is resolved by prompting, though:
  nothing in `CreateIamServiceAccountRunner` calls `interactive.GetString`
  or any other prompt to specify a missing value; an unresolved value fails
  validation instead. `cmd/describe/iamserviceaccount/cmd.go` prompts for a
  missing service account name, namespace, or role name the
  same way a future interactive `create` flow would.
- **Diagnostic logging**: `CreateIAMServiceAccount` retrieves a logger via
  `log.FromContext(ctx)` and emits structured `pkg/log` records around each
  AWS call, alongside whatever `pkg/aws/rolebridge`'s underlying
  `aws.Client` calls may log internally under `--debug`. None of this is
  visible without `--debug`, and none of it changes the `reporter.Infof`
  calls below. See
  [structured-logging.md's walkthrough of this same command](structured-logging.md#representative-path-iamserviceaccount-create)
  for the exact fields and call sequence.

The `Result` type's own doc comment states the ownership rule this example
demonstrates: "The CLI layer uses this to format output for the user. The
result carries domain values only, not preformatted console messages."

## Review Prompts

- Does every message belong to exactly one category, and does its owning
  layer match this document (core layer never produces user-facing output
  and CLI layer owns every category except the `pkg/log`/`pkg/logging`
  half of Diagnostic logging)?
- Is a progress message distinguishable from a final result because it
  fires during the operation rather than once, from a finished `Result`?
- Does a warning leave execution running, an error stop it, and a
  diagnostic log stay invisible without `--debug`, rather than any two of
  these blurring together?
- Is `--output json/yaml` built from the `Result`/domain type via
  `output.Print`, never from `reporter` strings?
- Does the command behave correctly when piped or run non-interactively: no
  silent `interactive.Get*` value-prompt block without `-i` (fails fast
  instead, where the command actually gates that field on
  `interactive.Enabled()`), no destructive `confirm.Prompt` confirmation
  without `-y` (independent of `-i` entirely), and no essential message
  silently dropped because it was gated on `IsTerminal()` by mistake?
