// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package helper

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/openshift/rosa/tests/utils/log"
)

// VerifierState is the state of a single subnet network verification as the
// ROSA CLI renders it.
type VerifierState string

const (
	// VerifierStatePending means the verification has not started yet.
	VerifierStatePending VerifierState = "pending"
	// VerifierStateRunning means the verification is in progress.
	VerifierStateRunning VerifierState = "running"
	// VerifierStatePassed is a terminal state: egress was verified.
	VerifierStatePassed VerifierState = "passed"
	// VerifierStateFailed is a terminal state: egress could not be verified.
	VerifierStateFailed VerifierState = "failed"
	// VerifierStateError means the status read itself failed for the subnet.
	// The CLI prints the error in place of a state and, under `--watch`,
	// stops tracking the subnet, so this must never count as terminal.
	VerifierStateError VerifierState = "error"
	// VerifierStateAbsent means the subnet was not reported at all.
	VerifierStateAbsent VerifierState = "absent"
)

// Failure classifications produced by this package. They exist so that an
// unobserved subnet, a failed status read, a run that never restarted, an
// incomplete verification, an unexpected terminal result and a missing, stale
// or unreadable inflight sync are never reported through the same message.
const (
	ClassVerifierSubnetNotObserved  = "verifier_subnet_not_observed"
	ClassVerifierStatusReadFailed   = "verifier_status_read_failed"
	ClassVerifierRunNotStarted      = "verifier_run_not_started_for_intended_subnet"
	ClassVerificationIncomplete     = "verification_incomplete"
	ClassUnexpectedTerminalResult   = "unexpected_terminal_result"
	ClassTerminalFailureNoDetail    = "terminal_failure_without_detail"
	ClassInflightAbsent             = "inflight_absent"
	ClassInflightWithoutSubnet      = "inflight_without_subnet_detail"
	ClassInflightStale              = "inflight_stale"
	ClassInflightFreshnessUnknown   = "inflight_freshness_unknown"
	ClassInflightFreshSubnetMissing = "inflight_fresh_subnet_missing"
	ClassSyncObservationFailed      = "sync_observation_failed"
)

// Error classes reported for a read that failed. The raw message is
// deliberately discarded: it can embed resource identifiers.
const (
	ErrorClassNotFound      = "status_not_found"
	ErrorClassNotAuthorized = "status_not_authorized"
	ErrorClassLookupFailed  = "status_lookup_failed"
)

// Literal fragments of the CLI output this package parses. They are a contract
// with cmd/verify/network and cmd/describe/cluster, so they are named once and
// shared with the fixtures that reproduce them.
const (
	// InflightLastRunLayout is the layout `rosa describe cluster` uses for the
	// `Last run` field of a failed inflight check. The day is space padded, so
	// both "Dec  7" and "Dec 11" parse with this single layout.
	InflightLastRunLayout = "Jan _2 2006 15:04:05 MST"

	inflightSectionHeader     = "Failed Inflight Checks"
	inflightIDPrefix          = "ID:"
	inflightLastRunPrefix     = "Last run:"
	inflightFooterPrefix      = "Please run"
	inflightOpaqueErrorPrefix = "An inflight error"
	inflightDetailBullet      = "- "

	// egressFailureMarker separates the failed branch of printStatus from its
	// error branch: both render as "<subnet>: <text>", and only a genuine
	// egress failure carries this marker.
	egressFailureMarker = "failed Unable to verify egress to:"
)

// CorrelationLimitationNote records, in every failure bundle, why a timestamp
// comparison must not be read as proof of attribution.
const CorrelationLimitationNote = "no API field links a network verification request to an " +
	"inflight check; freshness is established only against the pre-request baseline, " +
	"not by attributing a result to a specific verifier run"

var classificationExplanations = map[string]string{
	ClassVerifierSubnetNotObserved: "the CLI reported no status line for the subnet under test, " +
		"so the test could not observe whether a verification run started",
	ClassVerifierStatusReadFailed: "the status read for the subnet under test failed, " +
		"so its verification state is unknown",
	ClassVerifierRunNotStarted: "the verifier did not start a new run for the subnet under test, " +
		"so no later result can be attributed to this request",
	ClassVerificationIncomplete: "verification did not reach a terminal state for every subnet " +
		"this request restarted",
	ClassUnexpectedTerminalResult: "the subnet under test completed verification with an " +
		"unexpected terminal result; the egress failure this case depends on was never produced",
	ClassTerminalFailureNoDetail: "the subnet under test failed verification without reporting " +
		"any failure detail",
	ClassInflightAbsent: "no failed egress inflight check was reported for the cluster",
	ClassInflightWithoutSubnet: "a failed egress inflight check was reported but it named no " +
		"subnet, so only the generic warning was available",
	ClassInflightStale: "the only failed egress inflight checks reported were not newer than " +
		"the pre-request baseline",
	ClassInflightFreshnessUnknown: "the reported last run of the failed egress inflight check " +
		"could not be read, so its freshness could not be established",
	ClassInflightFreshSubnetMissing: "a fresh failed egress inflight check was reported but it " +
		"did not name the subnet under test",
	ClassSyncObservationFailed: "the cluster description could not be read during the sync " +
		"window, so no inflight observation was made",
}

var (
	subnetStatusLinePattern = regexp.MustCompile(
		`^(subnet-[0-9a-z]+), platform: ([^,]*), tags: (.*): ([a-z]+)$`)
	subnetPlainLinePattern = regexp.MustCompile(`^(subnet-[0-9a-z]+): (.+)$`)
	reporterPrefixPattern  = regexp.MustCompile(`^(INFO|WARN|ERR|DEBUG): `)
	endpointPattern        = regexp.MustCompile(`https?://([^\s/)\]",]+)`)
	accountDigitsPattern   = regexp.MustCompile(`\d{12}`)
	// authStatusPattern recognizes an HTTP 401 or 403 only where the message
	// reports it as a status. ocm-sdk-go renders a service error as
	// "status is 403" (errors.Error.Error), and a transport or client error
	// reports "403 Forbidden" or "status code 401". A bare 401 or 403 anywhere
	// in the text is not enough: a resource identifier such as
	// subnet-04010000000000000, or a service error code such as
	// CLUSTERS-MGMT-401, contains those digits without the message being an
	// authorization failure. No structured status is available to read
	// instead: the suite shells out to the CLI, so what reaches this function
	// is either a printed status line or the runner's "exit status N: <the
	// command's combined output>" (tests/utils/exec/rosacli/cmd_runner.go).
	authStatusPattern = regexp.MustCompile(
		`\b(?:status(?: code)?(?: is)?|http)[ :=]+(?:401|403)\b|\b(?:401|403) (?:unauthorized|forbidden)\b`)
	// The subnet header is matched unanchored: cmd/describe/cluster writes the
	// opaque error line without a trailing newline, so a subnet section can be
	// concatenated onto it.
	inflightSubnetPattern = regexp.MustCompile(
		`Invalid configurations on subnet '([^']+)' have been identified:`)
	inflightTitlePattern = regexp.MustCompile(`^Details for '([^']+)':`)
)

// ExplainClassification returns the sentence that belongs with a
// classification, so every distinct failure mode carries a distinct message.
func ExplainClassification(classification string) string {
	if explanation, known := classificationExplanations[classification]; known {
		return explanation
	}
	return classification
}

// SubnetVerification is one subnet status line of `rosa verify network`.
//
// Platform and Tags are empty for a failed or errored subnet: the CLI renders
// those states through a different branch that prints neither, so neither can
// be used to tell a fresh result from a stale one.
type SubnetVerification struct {
	SubnetID string
	Platform string
	Tags     string
	State    VerifierState
	// HasDetail records that a failed line carried failure text, whether or
	// not any endpoint could be parsed out of it. The details field is free
	// text, so absence of a parsed endpoint does not mean absence of detail.
	HasDetail     bool
	EgressTargets []string
	ErrorClass    string
}

// Terminal reports whether the verification reached a final state. An errored
// status read is not terminal.
func (s SubnetVerification) Terminal() bool {
	return s.State == VerifierStatePassed || s.State == VerifierStateFailed
}

// ParseVerifierStatusOutput parses the per-subnet lines printed by
// `rosa verify network`, both the status read the command performs right after
// submitting a run and the read performed by `--status-only`. Lines that are
// not subnet status lines are ignored, so the command footer and any log
// decoration are harmless.
func ParseVerifierStatusOutput(output string) map[string]SubnetVerification {
	result := map[string]SubnetVerification{}
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(reporterPrefixPattern.ReplaceAllString(strings.TrimSpace(raw), ""))
		if line == "" {
			continue
		}
		if match := subnetStatusLinePattern.FindStringSubmatch(line); match != nil {
			result[match[1]] = SubnetVerification{
				SubnetID: match[1],
				Platform: match[2],
				Tags:     match[3],
				State:    VerifierState(match[4]),
			}
			continue
		}
		if match := subnetPlainLinePattern.FindStringSubmatch(line); match != nil {
			result[match[1]] = parseSubnetPlainLine(match[1], match[2])
		}
	}
	return result
}

func parseSubnetPlainLine(subnetID string, remainder string) SubnetVerification {
	verification := SubnetVerification{SubnetID: subnetID}
	switch {
	case strings.HasPrefix(remainder, egressFailureMarker):
		verification.State = VerifierStateFailed
		detail := strings.TrimSpace(strings.TrimPrefix(remainder, egressFailureMarker))
		verification.HasDetail = detail != "" && detail != "[]"
		verification.EgressTargets = parseEgressTargets(detail)
	case isKnownState(remainder):
		verification.State = VerifierState(remainder)
	default:
		verification.State = VerifierStateError
		verification.ErrorClass = classifyStatusError(remainder)
	}
	return verification
}

func isKnownState(value string) bool {
	switch VerifierState(value) {
	case VerifierStatePending, VerifierStateRunning, VerifierStatePassed, VerifierStateFailed:
		return true
	default:
		return false
	}
}

// parseEgressTargets returns the host (with port when present) of every
// endpoint named in a failed line. Only the host is kept: these are public Red
// Hat and AWS service endpoints, and dropping the rest of the URL keeps any
// path or query out of the diagnostics. A host can still embed an AWS account
// ID, as a private registry endpoint does, so any twelve digit run is redacted.
func parseEgressTargets(line string) []string {
	hosts := []string{}
	for _, match := range endpointPattern.FindAllStringSubmatch(line, -1) {
		hosts = append(hosts, match[1])
	}
	// De-duplicate before redacting: two endpoints that differ only in the
	// digits being masked are still two endpoints.
	redacted := []string{}
	for _, host := range UniqueStringValues(hosts) {
		redacted = append(redacted, accountDigitsPattern.ReplaceAllString(host, log.RedactValue))
	}
	return redacted
}

// ClassifyStatusReadError reduces a failed read to one of the error classes
// above so that the raw message, which can embed identifiers, never reaches
// the diagnostics.
func ClassifyStatusReadError(err error) string {
	if err == nil {
		return ""
	}
	return classifyStatusError(err.Error())
}

func classifyStatusError(message string) string {
	lowered := strings.ToLower(message)
	switch {
	case strings.Contains(lowered, "not found"), strings.Contains(lowered, "no network verification"):
		return ErrorClassNotFound
	case strings.Contains(lowered, "forbidden"),
		strings.Contains(lowered, "unauthorized"),
		authStatusPattern.MatchString(lowered):
		return ErrorClassNotAuthorized
	default:
		return ErrorClassLookupFailed
	}
}

// SubnetProgress is what two observations of the same subnet establish.
type SubnetProgress struct {
	SubnetID string
	// First is the state observed immediately after the verification was
	// requested, Last the most recent state.
	First VerifierState
	Last  VerifierState
	// Platform is the platform the verifier reported for the subnet, when it
	// reported one. It is empty for a failed subnet because the CLI does not
	// print it there; that asymmetry is itself worth recording, because a
	// cluster whose subnets report different platforms is a sync-tracing lead.
	Platform string
	// FreshRunStarted is true when the subnet was still non-terminal at the
	// first observation. That transition is the only evidence available that
	// this request, rather than an earlier one, produced the final state: the
	// API exposes no run identifier and no timestamp on a subnet result.
	FreshRunStarted bool
	Terminal        bool
	HasDetail       bool
	EgressTargets   []string
	ErrorClass      string
}

// VerifierProgress is the classification of every expected subnet.
type VerifierProgress struct {
	Subnets map[string]SubnetProgress
	// Started lists the subnets this request actually restarted.
	Started []string
	// StaleNotRerun lists expected subnets that were already terminal when the
	// run was requested. The service does not restart every subnet of a
	// cluster, so these carry a result from an earlier run and prove nothing
	// about the current one.
	StaleNotRerun []string
	// Unattributable lists expected subnets whose final state cannot be tied
	// to this request: never reported, reported only after the request was
	// submitted, or errored at the first read.
	Unattributable []string
	// Errored lists subnets whose status read failed in either observation.
	// It is an orthogonal axis: such a subnet also appears in one of the
	// buckets above.
	Errored []string
	// AllStartedTerminal reports that every subnet in Started reached a
	// terminal state. It is vacuously true when Started is empty, so callers
	// must establish that the subnet they care about was started first.
	AllStartedTerminal bool
}

// ClassifyVerifierProgress compares the first observation of each expected
// subnet with the most recent one.
func ClassifyVerifierProgress(expected []string,
	first map[string]SubnetVerification,
	latest map[string]SubnetVerification) VerifierProgress {

	progress := VerifierProgress{
		Subnets:            map[string]SubnetProgress{},
		Started:            []string{},
		StaleNotRerun:      []string{},
		Unattributable:     []string{},
		Errored:            []string{},
		AllStartedTerminal: true,
	}

	for _, subnetID := range expected {
		firstObservation, seenFirst := first[subnetID]
		lastObservation, seenLast := latest[subnetID]
		if !seenLast {
			lastObservation = firstObservation
		}

		subnet := SubnetProgress{
			SubnetID:      subnetID,
			First:         VerifierStateAbsent,
			Last:          VerifierStateAbsent,
			Platform:      lastObservation.Platform,
			HasDetail:     lastObservation.HasDetail,
			EgressTargets: lastObservation.EgressTargets,
			ErrorClass:    lastObservation.ErrorClass,
		}
		if seenFirst {
			subnet.First = firstObservation.State
			if subnet.Platform == "" {
				subnet.Platform = firstObservation.Platform
			}
		}
		if seenFirst || seenLast {
			subnet.Last = lastObservation.State
		}
		subnet.Terminal = lastObservation.Terminal() && (seenFirst || seenLast)
		subnet.FreshRunStarted = subnet.First == VerifierStatePending ||
			subnet.First == VerifierStateRunning

		switch {
		case subnet.FreshRunStarted:
			progress.Started = append(progress.Started, subnetID)
			if !subnet.Terminal {
				progress.AllStartedTerminal = false
			}
		case subnet.First == VerifierStatePassed || subnet.First == VerifierStateFailed:
			progress.StaleNotRerun = append(progress.StaleNotRerun, subnetID)
		default:
			progress.Unattributable = append(progress.Unattributable, subnetID)
		}

		if subnet.First == VerifierStateError || subnet.Last == VerifierStateError {
			progress.Errored = append(progress.Errored, subnetID)
		}
		progress.Subnets[subnetID] = subnet
	}

	return progress
}

// ClassifyVerifierStart reports whether the request can be shown to have
// restarted the subnet under test, before anything is waited for. It returns
// an empty string when it can.
//
// The three rejections are kept apart on purpose: only one of them is a
// statement about the service. The other two say that the test observed
// nothing, which is not the same thing.
func ClassifyVerifierStart(progress VerifierProgress, subnetUnderTest string) string {
	subnet, expected := progress.Subnets[subnetUnderTest]
	switch {
	case !expected, subnet.First == VerifierStateAbsent:
		return ClassVerifierSubnetNotObserved
	case subnet.First == VerifierStateError:
		return ClassVerifierStatusReadFailed
	case !subnet.FreshRunStarted:
		return ClassVerifierRunNotStarted
	default:
		return ""
	}
}

// ClassifyVerifierFailure returns the first reason the subnet under test
// cannot be treated as a freshly verified, expected egress failure, or an
// empty string when it can.
func ClassifyVerifierFailure(progress VerifierProgress, subnetUnderTest string) string {
	if classification := ClassifyVerifierStart(progress, subnetUnderTest); classification != "" {
		return classification
	}
	subnet := progress.Subnets[subnetUnderTest]
	switch {
	case subnet.Last == VerifierStateError:
		return ClassVerifierStatusReadFailed
	case !progress.AllStartedTerminal, !subnet.Terminal:
		return ClassVerificationIncomplete
	case subnet.Last != VerifierStateFailed:
		return ClassUnexpectedTerminalResult
	case !subnet.HasDetail:
		return ClassTerminalFailureNoDetail
	default:
		return ""
	}
}

// InflightSummary is one failed egress inflight check as `rosa describe
// cluster` renders it.
type InflightSummary struct {
	ID string
	// LastRun is the service-reported end of the check. TimestampParsed is
	// false when the rendered value could not be parsed, in which case LastRun
	// must not be used for a freshness decision.
	LastRun         time.Time
	LastRunRaw      string
	TimestampParsed bool
	// Subnets lists the subnets named in the check details, in render order.
	Subnets []string
	// ErrorTitles and Endpoints are keyed by subnet.
	ErrorTitles map[string][]string
	Endpoints   map[string][]string
	// HasOpaqueError is true when the details carried a non-subnet error.
	HasOpaqueError bool
}

// FooterOnly reports a failed egress inflight check that named no subnet. The
// CLI still prints its generic "run rosa verify network" footer in that case,
// which is why the footer alone must never satisfy the sync assertion.
func (s InflightSummary) FooterOnly() bool {
	return len(s.Subnets) == 0
}

// HasSubnet reports whether the check details name the given subnet.
func (s InflightSummary) HasSubnet(subnetID string) bool {
	return SliceContains(s.Subnets, subnetID)
}

// ParseFailedInflightChecks parses the `Failed Inflight Checks` block of
// `rosa describe cluster`. It accepts both the tab indented form the CLI
// prints and the two space indented form ReflectClusterDescription produces,
// and it reads every check in the section, not only the first.
//
// Summaries are always returned. The error is non-nil only to report a
// rendered timestamp that could not be parsed, so the caller can surface that
// as a diagnostic without losing the rest of the block.
func ParseFailedInflightChecks(block string) ([]InflightSummary, error) {
	summaries := []InflightSummary{}
	var current *InflightSummary
	var currentSubnet string
	var parseErrors []string

	flush := func() {
		if current != nil {
			summaries = append(summaries, *current)
			current = nil
		}
	}

	for _, raw := range strings.Split(block, "\n") {
		line := strings.TrimSpace(strings.ReplaceAll(raw, "\t", " "))
		switch {
		case line == "" || strings.HasPrefix(line, inflightSectionHeader):
			continue
		case strings.HasPrefix(line, inflightFooterPrefix):
			// Generic footer: it closes the section.
			flush()
		case strings.HasPrefix(line, inflightIDPrefix):
			flush()
			current = &InflightSummary{
				ID:          strings.TrimSpace(strings.TrimPrefix(line, inflightIDPrefix)),
				ErrorTitles: map[string][]string{},
				Endpoints:   map[string][]string{},
			}
			currentSubnet = ""
		case current == nil:
			continue
		case strings.HasPrefix(line, inflightLastRunPrefix):
			current.LastRunRaw = strings.TrimSpace(strings.TrimPrefix(line, inflightLastRunPrefix))
			parsed, err := time.Parse(InflightLastRunLayout, current.LastRunRaw)
			if err != nil {
				parseErrors = append(parseErrors, fmt.Sprintf(
					"inflight check %s has an unparsable last run value", MaskResourceID(current.ID)))
				continue
			}
			current.LastRun = parsed
			current.TimestampParsed = true
		case strings.HasPrefix(line, inflightOpaqueErrorPrefix):
			current.HasOpaqueError = true
			// The error is rendered without a trailing newline, so a subnet
			// section may be appended to this same line.
			currentSubnet = parseInflightDetailLine(current, line, currentSubnet)
		default:
			currentSubnet = parseInflightDetailLine(current, line, currentSubnet)
		}
	}
	flush()
	return summaries, joinParseErrors(parseErrors)
}

func parseInflightDetailLine(summary *InflightSummary, line string, currentSubnet string) string {
	if matches := inflightSubnetPattern.FindAllStringSubmatch(line, -1); matches != nil {
		for _, match := range matches {
			summary.Subnets = append(summary.Subnets, match[1])
			currentSubnet = match[1]
		}
		return currentSubnet
	}
	if currentSubnet == "" {
		return currentSubnet
	}
	if match := inflightTitlePattern.FindStringSubmatch(line); match != nil {
		summary.ErrorTitles[currentSubnet] = append(summary.ErrorTitles[currentSubnet], match[1])
		return currentSubnet
	}
	if strings.HasPrefix(line, inflightDetailBullet) {
		summary.Endpoints[currentSubnet] = append(summary.Endpoints[currentSubnet],
			parseEgressTargets(line)...)
	}
	return currentSubnet
}

func joinParseErrors(parseErrors []string) error {
	if len(parseErrors) == 0 {
		return nil
	}
	return errors.New(strings.Join(parseErrors, "; "))
}

// inflightBaselineIndex is the pre-request state a candidate is judged against.
type inflightBaselineIndex struct {
	byID map[string]InflightSummary
}

func newInflightBaselineIndex(baseline []InflightSummary) inflightBaselineIndex {
	index := inflightBaselineIndex{byID: map[string]InflightSummary{}}
	for _, summary := range baseline {
		existing, seen := index.byID[summary.ID]
		if !seen || (summary.TimestampParsed && summary.LastRun.After(existing.LastRun)) {
			index.byID[summary.ID] = summary
		}
	}
	return index
}

// fresherThan reports whether the candidate is newer than the pre-request
// state. An identifier the baseline never held is new by definition. For an
// identifier it did hold, the comparison needs both timestamps: an unreadable
// one means "cannot prove fresh", never "fresh".
func (i inflightBaselineIndex) fresherThan(candidate InflightSummary) (fresh bool, readable bool) {
	if len(i.byID) == 0 {
		return true, true
	}
	previous, seen := i.byID[candidate.ID]
	if !seen {
		return true, true
	}
	if !candidate.TimestampParsed || !previous.TimestampParsed {
		return false, false
	}
	return candidate.LastRun.After(previous.LastRun), true
}

// SelectFreshInflight returns the first candidate that is newer than the
// pre-request baseline and whose details name subnetID. On success the second
// return value is empty; otherwise it classifies the miss and the first is nil.
//
// "Newer than the baseline" means a check identifier the baseline did not
// contain, or a strictly later service-reported last run for the same
// identifier. Both values come from the same service, so the comparison
// carries no clock skew. It does not, and cannot, establish that the check was
// produced by a particular verification request: see CorrelationLimitationNote.
func SelectFreshInflight(baseline []InflightSummary, candidates []InflightSummary,
	subnetID string) (*InflightSummary, string) {

	if len(candidates) == 0 {
		return nil, ClassInflightAbsent
	}

	index := newInflightBaselineIndex(baseline)
	fresh := []InflightSummary{}
	unreadable := false
	for _, candidate := range candidates {
		isFresh, readable := index.fresherThan(candidate)
		if !readable {
			unreadable = true
		}
		if isFresh {
			fresh = append(fresh, candidate)
		}
	}
	if len(fresh) == 0 {
		if unreadable {
			return nil, ClassInflightFreshnessUnknown
		}
		return nil, ClassInflightStale
	}

	footerOnly := true
	for i := range fresh {
		if fresh[i].HasSubnet(subnetID) {
			return &fresh[i], ""
		}
		if !fresh[i].FooterOnly() {
			footerOnly = false
		}
	}
	if footerOnly {
		return nil, ClassInflightWithoutSubnet
	}
	return nil, ClassInflightFreshSubnetMissing
}

// MaskResourceID keeps a resource prefix and the last five characters of an
// identifier so that records can be correlated within a run without
// publishing the identifier itself.
func MaskResourceID(id string) string {
	if id == "" {
		return ""
	}
	prefix := ""
	if index := strings.Index(id, "-"); index >= 0 && index <= 10 {
		prefix = id[:index+1]
	}
	remainder := id[len(prefix):]
	if len(remainder) <= 5 {
		return prefix + "..."
	}
	return prefix + "..." + remainder[len(remainder)-5:]
}

func maskAll(ids []string) []string {
	masked := make([]string, 0, len(ids))
	for _, id := range ids {
		masked = append(masked, MaskResourceID(id))
	}
	return masked
}

// FormatVerifierCensus renders the per-state tally of a progress snapshot. It
// is safe to log on a passing run.
func FormatVerifierCensus(progress VerifierProgress) string {
	census := map[VerifierState]int{}
	for _, subnet := range progress.Subnets {
		census[subnet.Last]++
	}
	return fmt.Sprintf(
		"verifier_state_census started=%d stale_not_rerun=%d unattributable=%d errored=%d "+
			"pending=%d running=%d passed=%d failed=%d error=%d absent=%d",
		len(progress.Started), len(progress.StaleNotRerun), len(progress.Unattributable),
		len(progress.Errored), census[VerifierStatePending], census[VerifierStateRunning],
		census[VerifierStatePassed], census[VerifierStateFailed], census[VerifierStateError],
		census[VerifierStateAbsent])
}

// FormatVerifierObservations renders the verifier side of a run as sanitized
// key=value lines. Subnet identifiers are masked and no raw CLI error text is
// reproduced. It carries no verdict; pair it with a bundle that does.
func FormatVerifierObservations(progress VerifierProgress) []string {
	subnetIDs := make([]string, 0, len(progress.Subnets))
	for subnetID := range progress.Subnets {
		subnetIDs = append(subnetIDs, subnetID)
	}
	sort.Strings(subnetIDs)

	lines := []string{FormatVerifierCensus(progress)}
	for _, subnetID := range subnetIDs {
		subnet := progress.Subnets[subnetID]
		lines = append(lines, fmt.Sprintf(
			"verifier_subnet subnet=%s first=%s last=%s platform=%q fresh_run_started=%t "+
				"terminal=%t detail_present=%t egress_endpoint_count=%d",
			MaskResourceID(subnetID), subnet.First, subnet.Last, subnet.Platform,
			subnet.FreshRunStarted, subnet.Terminal, subnet.HasDetail, len(subnet.EgressTargets)))
		if subnet.ErrorClass != "" {
			lines = append(lines, fmt.Sprintf("verifier_subnet_error subnet=%s error_class=%s",
				MaskResourceID(subnetID), subnet.ErrorClass))
		}
		if len(subnet.EgressTargets) > 0 {
			lines = append(lines, fmt.Sprintf("verifier_egress_detail subnet=%s endpoints=%q",
				MaskResourceID(subnetID), strings.Join(subnet.EgressTargets, ",")))
		}
	}
	return lines
}

// FormatVerifierDiagnostics is FormatVerifierObservations closed with the
// verdict and the correlation caveat, for a failure on the verifier side.
func FormatVerifierDiagnostics(progress VerifierProgress, classification string) []string {
	return append(FormatVerifierObservations(progress), formatVerdict(classification)...)
}

// FormatInflightDiagnostics renders the OCM and CLI side of a failure as
// sanitized key=value lines, closed with the verdict and the correlation
// caveat so that no reader infers attribution from a timestamp.
func FormatInflightDiagnostics(baseline []InflightSummary, latest []InflightSummary,
	classification string) []string {

	lines := []string{fmt.Sprintf("ocm_inflight_baseline blocks=%d", len(baseline))}
	lines = append(lines, formatInflightBlocks("ocm_inflight_baseline_block", baseline, nil, false)...)
	lines = append(lines, fmt.Sprintf("ocm_inflight blocks=%d", len(latest)))
	lines = append(lines, formatInflightBlocks("ocm_inflight_block", latest, baseline, true)...)

	footerOnly := false
	for _, summary := range latest {
		if summary.FooterOnly() {
			footerOnly = true
		}
	}
	lines = append(lines, fmt.Sprintf(
		"cli_observation failed_inflight_section_present=%t footer_without_subnet_detail=%t",
		len(latest) > 0, footerOnly))
	return append(lines, formatVerdict(classification)...)
}

func formatVerdict(classification string) []string {
	return []string{
		fmt.Sprintf("failure_classification %s", classification),
		fmt.Sprintf("failure_explanation %s", ExplainClassification(classification)),
		fmt.Sprintf("correlation_limitation %s", CorrelationLimitationNote),
	}
}

func formatInflightBlocks(key string, summaries []InflightSummary,
	baseline []InflightSummary, withFreshness bool) []string {

	index := newInflightBaselineIndex(baseline)
	lines := make([]string, 0, len(summaries))
	for _, summary := range summaries {
		titles := map[string]bool{}
		for _, subnetTitles := range summary.ErrorTitles {
			for _, title := range subnetTitles {
				titles[title] = true
			}
		}
		sortedTitles := make([]string, 0, len(titles))
		for title := range titles {
			sortedTitles = append(sortedTitles, title)
		}
		sort.Strings(sortedTitles)

		line := fmt.Sprintf("%s block=%s last_run=%q subnets=%q error_titles=%q "+
			"footer_only=%t opaque_error=%t",
			key, MaskResourceID(summary.ID), summary.LastRunRaw,
			strings.Join(maskAll(summary.Subnets), ","), strings.Join(sortedTitles, ","),
			summary.FooterOnly(), summary.HasOpaqueError)
		if withFreshness {
			fresh, readable := index.fresherThan(summary)
			line += fmt.Sprintf(" fresh_vs_baseline=%t freshness_readable=%t", fresh, readable)
		}
		lines = append(lines, line)
	}
	return lines
}

// FormatTimingDiagnostics renders durations rather than host-clock absolutes,
// so no timestamp from the test runner is compared against a service value.
// The service-reported last run of each inflight check is reported separately
// by FormatInflightDiagnostics.
func FormatTimingDiagnostics(completion time.Duration, sync time.Duration) []string {
	return []string{fmt.Sprintf("verifier_timing completion_elapsed=%s sync_elapsed=%s",
		completion.Round(time.Second), sync.Round(time.Second))}
}
