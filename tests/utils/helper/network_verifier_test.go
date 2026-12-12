// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package helper

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/openshift/rosa/tests/utils/log"
)

// Fixtures are synthetic. They reproduce the shape of the CLI output, never
// output captured from a real cluster.
const (
	subnetAlpha = "subnet-0a00000000000a001"
	subnetBeta  = "subnet-0b00000000000b002"
	subnetGamma = "subnet-0c00000000000c003"
	subnetDelta = "subnet-0d00000000000d004"

	checkFirst  = "check-00000000001"
	checkSecond = "check-00000000002"

	// A synthetic account number and ARN, so the sanitization guards have
	// something that would fail them if masking regressed.
	fixtureAccountID   = "123456789012"
	fixtureRegistry    = fixtureAccountID + ".dkr.ecr.us-west-2.amazonaws.com:443"
	fixtureInstallerID = "arn:aws:iam::" + fixtureAccountID + ":role/installer"
)

func statusLine(subnetID string, platform string, state string) string {
	return fmt.Sprintf("INFO: %s, platform: %s, tags: {\"Name\":\"osd-network-verifier\","+
		"\"red-hat-managed\":\"true\"}: %s", subnetID, platform, state)
}

func failedLine(subnetID string, endpoints ...string) string {
	rendered := make([]string, 0, len(endpoints))
	for _, endpoint := range endpoints {
		rendered = append(rendered, fmt.Sprintf("https://%s (Connection timed out)", endpoint))
	}
	return fmt.Sprintf("INFO: %s: failed Unable to verify egress to: [%s]",
		subnetID, strings.Join(rendered, " "))
}

func errorLine(subnetID string, message string) string {
	return fmt.Sprintf("INFO: %s: %s", subnetID, message)
}

// inflightBlock renders one failed egress inflight check the way
// `rosa describe cluster` does, at the requested indentation.
func inflightBlock(indent string, id string, lastRun string, subnets ...string) string {
	lines := []string{
		indent + "ID:                 " + id,
		indent + "Last run:           " + lastRun,
	}
	for _, subnet := range subnets {
		lines = append(lines,
			indent+"Invalid configurations on subnet '"+subnet+"' have been identified: ",
			indent+indent+"Details for 'Egress URL access issues':",
			indent+indent+indent+"- https://quay.io:443 (Connection timed out)")
	}
	return strings.Join(lines, "\n")
}

func inflightFooter() string {
	return "\tPlease run `rosa verify network -c example` after adjusting " +
		"the cluster's network configuration to remove the warning"
}

var _ = Describe("Network verifier status parsing", func() {
	It("parses platform, tags and state of a non terminal subnet", func() {
		parsed := ParseVerifierStatusOutput(statusLine(subnetAlpha, "aws-hcp", "running"))

		Expect(parsed).To(HaveLen(1))
		Expect(parsed[subnetAlpha].State).To(Equal(VerifierStateRunning))
		Expect(parsed[subnetAlpha].Platform).To(Equal("aws-hcp"))
		Expect(parsed[subnetAlpha].Tags).To(ContainSubstring("osd-network-verifier"))
		Expect(parsed[subnetAlpha].Terminal()).To(BeFalse())
	})

	It("parses a failed subnet and keeps only the endpoint hosts", func() {
		parsed := ParseVerifierStatusOutput(
			failedLine(subnetAlpha, "registry.redhat.io:443", "sts.us-west-2.amazonaws.com:443"))

		Expect(parsed[subnetAlpha].State).To(Equal(VerifierStateFailed))
		Expect(parsed[subnetAlpha].Terminal()).To(BeTrue())
		Expect(parsed[subnetAlpha].HasDetail).To(BeTrue())
		Expect(parsed[subnetAlpha].EgressTargets).To(
			ConsistOf("registry.redhat.io:443", "sts.us-west-2.amazonaws.com:443"))
	})

	It("redacts an account number embedded in an endpoint host", func() {
		parsed := ParseVerifierStatusOutput(failedLine(subnetAlpha, fixtureRegistry))

		Expect(parsed[subnetAlpha].EgressTargets).To(HaveLen(1))
		Expect(parsed[subnetAlpha].EgressTargets[0]).To(ContainSubstring(log.RedactValue))
		Expect(parsed[subnetAlpha].EgressTargets[0]).ToNot(ContainSubstring(fixtureAccountID))
	})

	It("keeps two endpoints that differ only in the digits it redacts", func() {
		other := "210987654321.dkr.ecr.us-west-2.amazonaws.com:443"
		parsed := ParseVerifierStatusOutput(failedLine(subnetAlpha, fixtureRegistry, other))

		Expect(parsed[subnetAlpha].EgressTargets).To(HaveLen(2))
	})

	It("does not require platform or tags on a failed line", func() {
		parsed := ParseVerifierStatusOutput(failedLine(subnetAlpha, "quay.io:443"))

		Expect(parsed[subnetAlpha].Platform).To(BeEmpty())
		Expect(parsed[subnetAlpha].Tags).To(BeEmpty())
	})

	It("records a failed subnet whose detail carries no parsable endpoint", func() {
		parsed := ParseVerifierStatusOutput(
			errorLine(subnetAlpha,
				"failed Unable to verify egress to: [name resolution timed out]"))

		Expect(parsed[subnetAlpha].State).To(Equal(VerifierStateFailed))
		Expect(parsed[subnetAlpha].HasDetail).To(BeTrue())
		Expect(parsed[subnetAlpha].EgressTargets).To(BeEmpty())
	})

	It("reports a failed subnet that carries no detail at all", func() {
		parsed := ParseVerifierStatusOutput(errorLine(subnetAlpha, "failed"))

		Expect(parsed[subnetAlpha].State).To(Equal(VerifierStateFailed))
		Expect(parsed[subnetAlpha].HasDetail).To(BeFalse())
	})

	It("does not mistake a status read error beginning with failed for a verification failure", func() {
		parsed := ParseVerifierStatusOutput(
			errorLine(subnetAlpha, "failed to get network verification: resource not found"))

		Expect(parsed[subnetAlpha].State).To(Equal(VerifierStateError))
		Expect(parsed[subnetAlpha].Terminal()).To(BeFalse())
		Expect(parsed[subnetAlpha].ErrorClass).To(Equal(ErrorClassNotFound))
	})

	It("classifies an authorization error", func() {
		parsed := ParseVerifierStatusOutput(errorLine(subnetAlpha, "status 403 Forbidden"))

		Expect(parsed[subnetAlpha].ErrorClass).To(Equal(ErrorClassNotAuthorized))
	})

	It("falls back to a generic lookup failure class", func() {
		parsed := ParseVerifierStatusOutput(errorLine(subnetAlpha, "connection reset by peer"))

		Expect(parsed[subnetAlpha].State).To(Equal(VerifierStateError))
		Expect(parsed[subnetAlpha].ErrorClass).To(Equal(ErrorClassLookupFailed))
	})

	It("ignores the command footer and its subnet list", func() {
		output := strings.Join([]string{
			statusLine(subnetAlpha, "aws-hcp", "pending"),
			"INFO: Run the following command to wait for verification to all subnets to complete:",
			"rosa verify network --watch --status-only --region us-west-2 --subnet-ids " +
				subnetBeta + "," + subnetGamma,
		}, "\n")

		parsed := ParseVerifierStatusOutput(output)

		Expect(parsed).To(HaveLen(1))
		Expect(parsed).To(HaveKey(subnetAlpha))
	})
})

var _ = Describe("Network verifier progress classification", func() {
	expected := []string{subnetAlpha, subnetBeta, subnetGamma}

	It("does not treat a mixed running and terminal set as complete", func() {
		first := ParseVerifierStatusOutput(strings.Join([]string{
			statusLine(subnetAlpha, "aws-hcp", "pending"),
			statusLine(subnetBeta, "aws-hcp", "pending"),
			statusLine(subnetGamma, "aws-hcp", "pending"),
		}, "\n"))
		latest := ParseVerifierStatusOutput(strings.Join([]string{
			statusLine(subnetAlpha, "aws-hcp", "running"),
			statusLine(subnetBeta, "aws-hcp", "passed"),
			failedLine(subnetGamma, "quay.io:443"),
		}, "\n"))

		progress := ClassifyVerifierProgress(expected, first, latest)

		Expect(progress.Started).To(ConsistOf(subnetAlpha, subnetBeta, subnetGamma))
		Expect(progress.AllStartedTerminal).To(BeFalse())
		Expect(progress.Subnets[subnetAlpha].Terminal).To(BeFalse())
		Expect(progress.Subnets[subnetGamma].Terminal).To(BeTrue())
		Expect(ClassifyVerifierFailure(progress, subnetAlpha)).To(Equal(ClassVerificationIncomplete))
	})

	It("does not treat an all running set as complete", func() {
		first := ParseVerifierStatusOutput(strings.Join([]string{
			statusLine(subnetAlpha, "aws-hcp", "running"),
			statusLine(subnetBeta, "aws-hcp", "running"),
			statusLine(subnetGamma, "aws-hcp", "running"),
		}, "\n"))

		progress := ClassifyVerifierProgress(expected, first, first)

		Expect(progress.AllStartedTerminal).To(BeFalse())
		Expect(progress.StaleNotRerun).To(BeEmpty())
	})

	It("reports a fully terminal started set as complete", func() {
		first := ParseVerifierStatusOutput(strings.Join([]string{
			statusLine(subnetAlpha, "aws-hcp", "running"),
			statusLine(subnetBeta, "aws-hcp", "running"),
			statusLine(subnetGamma, "aws-hcp", "running"),
		}, "\n"))
		latest := ParseVerifierStatusOutput(strings.Join([]string{
			failedLine(subnetAlpha, "quay.io:443"),
			statusLine(subnetBeta, "aws-hcp", "passed"),
			statusLine(subnetGamma, "aws-hcp", "passed"),
		}, "\n"))

		progress := ClassifyVerifierProgress(expected, first, latest)

		Expect(progress.AllStartedTerminal).To(BeTrue())
		Expect(progress.Subnets[subnetAlpha].FreshRunStarted).To(BeTrue())
		Expect(ClassifyVerifierFailure(progress, subnetAlpha)).To(BeEmpty())
	})

	It("keeps the platform the verifier reported before the subnet failed", func() {
		first := ParseVerifierStatusOutput(statusLine(subnetAlpha, "aws-hcp", "running"))
		latest := ParseVerifierStatusOutput(failedLine(subnetAlpha, "quay.io:443"))

		progress := ClassifyVerifierProgress([]string{subnetAlpha}, first, latest)

		Expect(progress.Subnets[subnetAlpha].Platform).To(Equal("aws-hcp"))
	})

	It("treats a subnet already terminal at the first read as stale, not as a fresh pass", func() {
		first := ParseVerifierStatusOutput(strings.Join([]string{
			statusLine(subnetAlpha, "aws-classic", "running"),
			statusLine(subnetBeta, "aws-hcp", "passed"),
			statusLine(subnetGamma, "aws-hcp", "passed"),
		}, "\n"))
		latest := ParseVerifierStatusOutput(strings.Join([]string{
			failedLine(subnetAlpha, "quay.io:443"),
			statusLine(subnetBeta, "aws-hcp", "passed"),
			statusLine(subnetGamma, "aws-hcp", "passed"),
		}, "\n"))

		progress := ClassifyVerifierProgress(expected, first, latest)

		Expect(progress.Started).To(ConsistOf(subnetAlpha))
		Expect(progress.StaleNotRerun).To(ConsistOf(subnetBeta, subnetGamma))
		Expect(progress.Subnets[subnetBeta].FreshRunStarted).To(BeFalse())
		Expect(progress.AllStartedTerminal).To(BeTrue())
		Expect(ClassifyVerifierStart(progress, subnetBeta)).To(Equal(ClassVerifierRunNotStarted))
	})

	It("is vacuously complete when the request restarted nothing", func() {
		first := ParseVerifierStatusOutput(strings.Join([]string{
			statusLine(subnetAlpha, "aws-hcp", "passed"),
			statusLine(subnetBeta, "aws-hcp", "passed"),
			statusLine(subnetGamma, "aws-hcp", "passed"),
		}, "\n"))

		progress := ClassifyVerifierProgress(expected, first, first)

		Expect(progress.Started).To(BeEmpty())
		Expect(progress.StaleNotRerun).To(ConsistOf(subnetAlpha, subnetBeta, subnetGamma))
		Expect(progress.AllStartedTerminal).To(BeTrue())
		// The start gate is what stops a vacuous completion from being read
		// as a result, so it must reject every subnet here.
		Expect(ClassifyVerifierFailure(progress, subnetAlpha)).To(Equal(ClassVerifierRunNotStarted))
	})

	It("reports an expected subnet the CLI never mentioned", func() {
		first := ParseVerifierStatusOutput(statusLine(subnetAlpha, "aws-hcp", "running"))
		latest := ParseVerifierStatusOutput(failedLine(subnetAlpha, "quay.io:443"))

		progress := ClassifyVerifierProgress([]string{subnetAlpha, subnetDelta}, first, latest)

		Expect(progress.Unattributable).To(ConsistOf(subnetDelta))
		Expect(progress.Subnets[subnetDelta].First).To(Equal(VerifierStateAbsent))
		Expect(progress.Subnets[subnetDelta].Terminal).To(BeFalse())
		Expect(ClassifyVerifierStart(progress, subnetDelta)).
			To(Equal(ClassVerifierSubnetNotObserved))
	})

	It("reports an empty observation as unobserved rather than as a service verdict", func() {
		progress := ClassifyVerifierProgress([]string{subnetAlpha},
			map[string]SubnetVerification{}, map[string]SubnetVerification{})

		Expect(ClassifyVerifierStart(progress, subnetAlpha)).
			To(Equal(ClassVerifierSubnetNotObserved))
		Expect(ExplainClassification(ClassVerifierSubnetNotObserved)).
			To(ContainSubstring("could not observe"))
	})

	It("never counts an errored status read as a completed verification", func() {
		first := ParseVerifierStatusOutput(strings.Join([]string{
			statusLine(subnetAlpha, "aws-hcp", "running"),
			statusLine(subnetBeta, "aws-hcp", "running"),
		}, "\n"))
		latest := ParseVerifierStatusOutput(strings.Join([]string{
			failedLine(subnetAlpha, "quay.io:443"),
			errorLine(subnetBeta, "failed to get network verification: resource not found"),
		}, "\n"))

		progress := ClassifyVerifierProgress([]string{subnetAlpha, subnetBeta}, first, latest)

		Expect(progress.Errored).To(ConsistOf(subnetBeta))
		Expect(progress.AllStartedTerminal).To(BeFalse())
		Expect(progress.Subnets[subnetBeta].Terminal).To(BeFalse())
		Expect(ClassifyVerifierFailure(progress, subnetBeta)).
			To(Equal(ClassVerifierStatusReadFailed))
	})

	It("reports a status read that already failed at the first observation", func() {
		first := ParseVerifierStatusOutput(
			errorLine(subnetAlpha, "failed to get network verification: resource not found"))
		latest := ParseVerifierStatusOutput(statusLine(subnetAlpha, "aws-hcp", "passed"))

		progress := ClassifyVerifierProgress([]string{subnetAlpha}, first, latest)

		Expect(progress.Errored).To(ConsistOf(subnetAlpha))
		Expect(progress.Started).To(BeEmpty())
		Expect(progress.Unattributable).To(ConsistOf(subnetAlpha))
		Expect(ClassifyVerifierStart(progress, subnetAlpha)).
			To(Equal(ClassVerifierStatusReadFailed))
	})

	It("separates an unexpected terminal result from an incomplete verification", func() {
		first := ParseVerifierStatusOutput(statusLine(subnetAlpha, "aws-hcp", "running"))
		passed := ParseVerifierStatusOutput(statusLine(subnetAlpha, "aws-hcp", "passed"))
		running := ParseVerifierStatusOutput(statusLine(subnetAlpha, "aws-hcp", "running"))

		unexpected := ClassifyVerifierProgress([]string{subnetAlpha}, first, passed)
		incomplete := ClassifyVerifierProgress([]string{subnetAlpha}, first, running)

		Expect(ClassifyVerifierFailure(unexpected, subnetAlpha)).
			To(Equal(ClassUnexpectedTerminalResult))
		Expect(ClassifyVerifierFailure(incomplete, subnetAlpha)).
			To(Equal(ClassVerificationIncomplete))
		Expect(ExplainClassification(ClassUnexpectedTerminalResult)).
			ToNot(Equal(ExplainClassification(ClassVerificationIncomplete)))
	})

	It("reports a terminal failure that carried no detail", func() {
		first := ParseVerifierStatusOutput(statusLine(subnetAlpha, "aws-hcp", "running"))
		latest := ParseVerifierStatusOutput(errorLine(subnetAlpha, "failed"))

		progress := ClassifyVerifierProgress([]string{subnetAlpha}, first, latest)

		Expect(ClassifyVerifierFailure(progress, subnetAlpha)).
			To(Equal(ClassTerminalFailureNoDetail))
	})
})

var _ = Describe("Failed inflight check parsing", func() {
	It("parses the tab indented form the CLI prints", func() {
		summaries, err := ParseFailedInflightChecks(
			inflightBlock("\t", checkFirst, "Dec  7 2026 19:13:22 UTC", subnetAlpha))

		Expect(err).ToNot(HaveOccurred())
		Expect(summaries).To(HaveLen(1))
		Expect(summaries[0].ID).To(Equal(checkFirst))
		Expect(summaries[0].Subnets).To(ConsistOf(subnetAlpha))
		Expect(summaries[0].TimestampParsed).To(BeTrue())
		Expect(summaries[0].ErrorTitles[subnetAlpha]).To(ConsistOf("Egress URL access issues"))
		Expect(summaries[0].Endpoints[subnetAlpha]).To(ConsistOf("quay.io:443"))
	})

	It("parses indentation variants identically", func() {
		tabbed, errTabbed := ParseFailedInflightChecks(
			inflightBlock("\t", checkFirst, "Dec  7 2026 19:13:22 UTC", subnetAlpha))
		spaced, errSpaced := ParseFailedInflightChecks(
			inflightBlock("  ", checkFirst, "Dec  7 2026 19:13:22 UTC", subnetAlpha))
		flat, errFlat := ParseFailedInflightChecks(
			inflightBlock("", checkFirst, "Dec  7 2026 19:13:22 UTC", subnetAlpha))

		Expect(errTabbed).ToNot(HaveOccurred())
		Expect(errSpaced).ToNot(HaveOccurred())
		Expect(errFlat).ToNot(HaveOccurred())
		Expect(spaced).To(Equal(tabbed))
		Expect(flat).To(Equal(tabbed))
	})

	It("parses every subnet of a single check", func() {
		summaries, err := ParseFailedInflightChecks(inflightBlock("\t", checkFirst,
			"Dec 11 2026 12:49:44 UTC", subnetAlpha, subnetBeta, subnetGamma))

		Expect(err).ToNot(HaveOccurred())
		Expect(summaries).To(HaveLen(1))
		Expect(summaries[0].Subnets).To(ConsistOf(subnetAlpha, subnetBeta, subnetGamma))
		Expect(summaries[0].HasSubnet(subnetBeta)).To(BeTrue())
		Expect(summaries[0].HasSubnet(subnetDelta)).To(BeFalse())
	})

	It("parses every check of a multiple check section and keeps them apart", func() {
		section := strings.Join([]string{
			inflightBlock("\t", checkFirst, "Dec  7 2026 19:13:22 UTC", subnetAlpha),
			inflightBlock("\t", checkSecond, "Dec 11 2026 12:49:44 UTC", subnetBeta, subnetGamma),
			"",
			inflightFooter(),
		}, "\n")

		summaries, err := ParseFailedInflightChecks(section)

		Expect(err).ToNot(HaveOccurred())
		Expect(summaries).To(HaveLen(2))
		Expect(summaries[0].ID).To(Equal(checkFirst))
		Expect(summaries[0].Subnets).To(ConsistOf(subnetAlpha))
		Expect(summaries[1].ID).To(Equal(checkSecond))
		Expect(summaries[1].Subnets).To(ConsistOf(subnetBeta, subnetGamma))
	})

	It("parses both single digit and two digit days", func() {
		single, err := ParseFailedInflightChecks(
			inflightBlock("\t", checkFirst, "Dec  7 2026 19:13:22 UTC", subnetAlpha))
		Expect(err).ToNot(HaveOccurred())
		double, err := ParseFailedInflightChecks(
			inflightBlock("\t", checkSecond, "Dec 11 2026 12:49:44 UTC", subnetAlpha))
		Expect(err).ToNot(HaveOccurred())

		Expect(single[0].LastRun).To(Equal(
			time.Date(2026, time.December, 7, 19, 13, 22, 0, time.UTC)))
		Expect(double[0].LastRun).To(Equal(
			time.Date(2026, time.December, 11, 12, 49, 44, 0, time.UTC)))
	})

	It("keeps the block and reports an unparsable timestamp", func() {
		summaries, err := ParseFailedInflightChecks(
			inflightBlock("\t", checkFirst, "not a timestamp", subnetAlpha))

		Expect(err).To(HaveOccurred())
		Expect(err.Error()).ToNot(ContainSubstring(checkFirst))
		Expect(summaries).To(HaveLen(1))
		Expect(summaries[0].TimestampParsed).To(BeFalse())
		Expect(summaries[0].Subnets).To(ConsistOf(subnetAlpha))
	})

	It("recognizes a check that names no subnet as footer only", func() {
		block := strings.Join([]string{
			"\tID:                 " + checkFirst,
			"\tLast run:           Dec 11 2026 12:49:44 UTC",
			"\tAn inflight error 'error' has occurred: something went wrong",
			"",
			inflightFooter(),
		}, "\n")

		summaries, err := ParseFailedInflightChecks(block)

		Expect(err).ToNot(HaveOccurred())
		Expect(summaries).To(HaveLen(1))
		Expect(summaries[0].FooterOnly()).To(BeTrue())
		Expect(summaries[0].HasOpaqueError).To(BeTrue())
	})

	It("attributes a subnet appended to the opaque error line", func() {
		// cmd/describe/cluster renders the opaque error without a trailing
		// newline and iterates the details in map order, so a subnet section
		// can be concatenated onto it.
		block := strings.Join([]string{
			"\tID:                 " + checkFirst,
			"\tLast run:           Dec 11 2026 12:49:44 UTC",
			"\tAn inflight error 'error' has occurred: boom" +
				"Invalid configurations on subnet '" + subnetAlpha + "' have been identified: ",
			"\t\tDetails for 'Egress URL access issues':",
			"\t\t\t- https://quay.io:443 (Connection timed out)",
		}, "\n")

		summaries, err := ParseFailedInflightChecks(block)

		Expect(err).ToNot(HaveOccurred())
		Expect(summaries).To(HaveLen(1))
		Expect(summaries[0].HasOpaqueError).To(BeTrue())
		Expect(summaries[0].FooterOnly()).To(BeFalse())
		Expect(summaries[0].Subnets).To(ConsistOf(subnetAlpha))
		Expect(summaries[0].Endpoints[subnetAlpha]).To(ConsistOf("quay.io:443"))
	})

	It("returns nothing for an empty section", func() {
		summaries, err := ParseFailedInflightChecks("")

		Expect(err).ToNot(HaveOccurred())
		Expect(summaries).To(BeEmpty())
	})
})

var _ = Describe("Inflight freshness selection", func() {
	parse := func(id string, lastRun string, subnets ...string) []InflightSummary {
		summaries, err := ParseFailedInflightChecks(inflightBlock("\t", id, lastRun, subnets...))
		Expect(err).ToNot(HaveOccurred())
		return summaries
	}
	// parseUnreadable builds a block whose rendered last run cannot be parsed,
	// which ParseFailedInflightChecks reports as an error by design.
	parseUnreadable := func(id string, subnets ...string) []InflightSummary {
		summaries, err := ParseFailedInflightChecks(
			inflightBlock("\t", id, "not a timestamp", subnets...))
		Expect(err).To(HaveOccurred())
		return summaries
	}
	early := "Dec  7 2026 19:13:22 UTC"
	late := "Dec 11 2026 12:49:44 UTC"

	It("rejects a result identical to the baseline as stale", func() {
		baseline := parse(checkFirst, early, subnetAlpha)

		selected, classification := SelectFreshInflight(baseline, baseline, subnetAlpha)

		Expect(selected).To(BeNil())
		Expect(classification).To(Equal(ClassInflightStale))
	})

	It("accepts a new check identifier even when the last run is unchanged", func() {
		selected, classification := SelectFreshInflight(
			parse(checkFirst, early, subnetAlpha), parse(checkSecond, early, subnetAlpha), subnetAlpha)

		Expect(classification).To(BeEmpty())
		Expect(selected).ToNot(BeNil())
		Expect(selected.ID).To(Equal(checkSecond))
	})

	It("accepts the same check identifier with a strictly later last run", func() {
		selected, classification := SelectFreshInflight(
			parse(checkFirst, early, subnetAlpha), parse(checkFirst, late, subnetAlpha), subnetAlpha)

		Expect(classification).To(BeEmpty())
		Expect(selected).ToNot(BeNil())
	})

	It("accepts any matching candidate when the baseline was empty", func() {
		selected, classification := SelectFreshInflight(
			nil, parse(checkFirst, late, subnetAlpha), subnetAlpha)

		Expect(classification).To(BeEmpty())
		Expect(selected).ToNot(BeNil())
	})

	It("compares a known identifier against its own baseline entry, not the newest one", func() {
		baseline := append(parse(checkFirst, early, subnetAlpha),
			parse(checkSecond, late, subnetBeta)...)
		candidates := parse(checkFirst, "Dec  9 2026 10:00:00 UTC", subnetAlpha)

		selected, classification := SelectFreshInflight(baseline, candidates, subnetAlpha)

		Expect(classification).To(BeEmpty())
		Expect(selected).ToNot(BeNil())
	})

	It("rejects a fresh result that does not name the subnet under test", func() {
		selected, classification := SelectFreshInflight(
			parse(checkFirst, early, subnetAlpha), parse(checkSecond, late, subnetBeta), subnetAlpha)

		Expect(selected).To(BeNil())
		Expect(classification).To(Equal(ClassInflightFreshSubnetMissing))
	})

	It("rejects a fresh result that names no subnet at all", func() {
		selected, classification := SelectFreshInflight(nil, parse(checkSecond, late), subnetAlpha)

		Expect(selected).To(BeNil())
		Expect(classification).To(Equal(ClassInflightWithoutSubnet))
	})

	It("reports an absent section", func() {
		selected, classification := SelectFreshInflight(nil, nil, subnetAlpha)

		Expect(selected).To(BeNil())
		Expect(classification).To(Equal(ClassInflightAbsent))
	})

	It("reports an unreadable timestamp as unknown freshness, not as service staleness", func() {
		baseline := parse(checkFirst, early, subnetAlpha)
		candidates := parseUnreadable(checkFirst, subnetAlpha)

		selected, classification := SelectFreshInflight(baseline, candidates, subnetAlpha)

		Expect(selected).To(BeNil())
		Expect(classification).To(Equal(ClassInflightFreshnessUnknown))
		Expect(ExplainClassification(classification)).ToNot(
			Equal(ExplainClassification(ClassInflightStale)))
	})

	It("reports an unreadable baseline timestamp as unknown rather than accepting the candidate", func() {
		baseline := parseUnreadable(checkFirst, subnetAlpha)
		candidates := parse(checkFirst, late, subnetAlpha)

		selected, classification := SelectFreshInflight(baseline, candidates, subnetAlpha)

		Expect(selected).To(BeNil())
		Expect(classification).To(Equal(ClassInflightFreshnessUnknown))
	})
})

var _ = Describe("Diagnostic sanitization", func() {
	It("keeps only the resource prefix and the last five characters", func() {
		Expect(MaskResourceID(subnetAlpha)).To(Equal("subnet-...0a001"))
	})

	It("fully masks a short or empty identifier", func() {
		Expect(MaskResourceID("")).To(BeEmpty())
		Expect(MaskResourceID("subnet-abc")).To(Equal("subnet-..."))
		Expect(MaskResourceID("abcd")).To(Equal("..."))
	})

	It("emits no raw identifier in the verifier diagnostics", func() {
		first := ParseVerifierStatusOutput(strings.Join([]string{
			statusLine(subnetAlpha, "aws-hcp", "running"),
			statusLine(subnetBeta, "aws-hcp", "passed"),
		}, "\n"))
		latest := ParseVerifierStatusOutput(strings.Join([]string{
			failedLine(subnetAlpha, "registry.redhat.io:443", fixtureRegistry),
			errorLine(subnetBeta, "failed to assume "+fixtureInstallerID+": resource not found"),
		}, "\n"))
		progress := ClassifyVerifierProgress([]string{subnetAlpha, subnetBeta, subnetDelta},
			first, latest)

		lines := strings.Join(
			FormatVerifierDiagnostics(progress, ClassVerificationIncomplete), "\n")

		expectSanitized(lines)
		Expect(lines).To(ContainSubstring("verifier_state_census"))
		Expect(lines).To(ContainSubstring("error_class=" + ErrorClassNotFound))
		Expect(lines).To(ContainSubstring("registry.redhat.io:443"))
		Expect(lines).To(ContainSubstring("platform=\"aws-hcp\""))
		Expect(lines).To(ContainSubstring("failure_classification " + ClassVerificationIncomplete))
		Expect(lines).To(ContainSubstring(CorrelationLimitationNote))
	})

	It("emits no raw identifier in the inflight diagnostics and always states the caveat", func() {
		baseline, err := ParseFailedInflightChecks(
			inflightBlock("\t", checkFirst, "Dec  7 2026 19:13:22 UTC", subnetBeta))
		Expect(err).ToNot(HaveOccurred())
		latest, err := ParseFailedInflightChecks(
			inflightBlock("\t", checkSecond, "Dec 11 2026 12:49:44 UTC", subnetAlpha))
		Expect(err).ToNot(HaveOccurred())

		lines := strings.Join(
			FormatInflightDiagnostics(baseline, latest, ClassInflightFreshSubnetMissing), "\n")

		expectSanitized(lines)
		Expect(lines).To(ContainSubstring("fresh_vs_baseline=true"))
		Expect(lines).To(ContainSubstring("freshness_readable=true"))
		Expect(lines).To(ContainSubstring("failure_classification " + ClassInflightFreshSubnetMissing))
		Expect(lines).To(ContainSubstring(CorrelationLimitationNote))
	})

	It("reports the census without a verdict on a run that has not failed", func() {
		first := ParseVerifierStatusOutput(statusLine(subnetAlpha, "aws-hcp", "running"))

		census := FormatVerifierCensus(ClassifyVerifierProgress([]string{subnetAlpha}, first, first))

		Expect(census).To(ContainSubstring("started=1"))
		Expect(census).ToNot(ContainSubstring("failure_classification"))
	})

	It("reports timings as durations only", func() {
		lines := strings.Join(FormatTimingDiagnostics(99*time.Second, 600*time.Second), "\n")

		Expect(lines).To(ContainSubstring("completion_elapsed=1m39s"))
		Expect(lines).To(ContainSubstring("sync_elapsed=10m0s"))
	})

	It("classifies a read error without reproducing its message", func() {
		Expect(ClassifyStatusReadError(nil)).To(BeEmpty())
		Expect(ClassifyStatusReadError(fmt.Errorf("subnet %s not found", subnetAlpha))).
			To(Equal(ErrorClassNotFound))
		Expect(ClassifyStatusReadError(fmt.Errorf("boom"))).To(Equal(ErrorClassLookupFailed))
	})

	DescribeTable("recognizes an authorization failure only where a status says so",
		func(message string, expected string) {
			Expect(ClassifyStatusReadError(fmt.Errorf("%s", message))).To(Equal(expected))
		},
		// The forms ocm-sdk-go and the CLI actually produce. errors.Error
		// renders a service error as "status is <code>".
		Entry("sdk service error, forbidden",
			"status is 403, identifier is '81', code is 'CLUSTERS-MGMT-403'",
			ErrorClassNotAuthorized),
		Entry("sdk service error, unauthorized", "status is 401", ErrorClassNotAuthorized),
		Entry("transport status code", "unexpected status code 403", ErrorClassNotAuthorized),
		Entry("http status phrase", "HTTP 401 while reading the subnet", ErrorClassNotAuthorized),
		Entry("status line", "403 Forbidden", ErrorClassNotAuthorized),
		Entry("reason word only", "the request was Unauthorized", ErrorClassNotAuthorized),
		// The shape the runner actually hands to ClassifyStatusReadError: the
		// exec error prefixed to the command's combined output.
		Entry("runner-wrapped service error",
			"exit status 1: ERR: Failed to get network verification: status is 403",
			ErrorClassNotAuthorized),

		// Messages that merely contain the digits must stay generic, or the
		// diagnostics would blame authorization for an unrelated failure.
		Entry("identifier embedding 401",
			"subnet-04010000000000000: connection reset by peer", ErrorClassLookupFailed),
		Entry("identifier embedding 403",
			"failed to read subnet-0403abcdef0123456: i/o timeout", ErrorClassLookupFailed),
		Entry("service error code embedding 401 without that status",
			"status is 500, code is 'CLUSTERS-MGMT-401'", ErrorClassLookupFailed),
		Entry("digits inside a longer number", "retried 4031 times", ErrorClassLookupFailed),
		Entry("digits with no status context", "operation identifier is '403'",
			ErrorClassLookupFailed),
		Entry("runner-wrapped failure whose only digits are in an identifier",
			"exit status 1: ERR: subnet-04010000000000000: connection reset by peer",
			ErrorClassLookupFailed),
		Entry("the runner's own exit status is not an HTTP status",
			"exit status 1: ERR: i/o timeout", ErrorClassLookupFailed),
		Entry("a status that is neither 401 nor 403", "status is 404 but the body was empty",
			ErrorClassLookupFailed),
	)

	It("gives every classification its own explanation", func() {
		seen := map[string]bool{}
		for _, classification := range []string{
			ClassVerifierSubnetNotObserved, ClassVerifierStatusReadFailed,
			ClassVerifierRunNotStarted, ClassVerificationIncomplete,
			ClassUnexpectedTerminalResult, ClassTerminalFailureNoDetail,
			ClassInflightAbsent, ClassInflightWithoutSubnet, ClassInflightStale,
			ClassInflightFreshnessUnknown, ClassInflightFreshSubnetMissing,
			ClassSyncObservationFailed,
		} {
			explanation := ExplainClassification(classification)
			Expect(explanation).ToNot(Equal(classification),
				"classification %s has no explanation", classification)
			Expect(seen).ToNot(HaveKey(explanation),
				"classification %s shares an explanation with another class", classification)
			seen[explanation] = true
		}
	})
})

// expectSanitized asserts that a diagnostic bundle carries no full resource
// identifier, no AWS account number and no ARN.
func expectSanitized(lines string) {
	for _, identifier := range []string{
		subnetAlpha, subnetBeta, subnetGamma, subnetDelta, checkFirst, checkSecond,
		fixtureAccountID, fixtureInstallerID,
	} {
		ExpectWithOffset(1, lines).ToNot(ContainSubstring(identifier))
	}
	ExpectWithOffset(1, regexp.MustCompile(`\d{12}`).MatchString(lines)).To(BeFalse())
	ExpectWithOffset(1, lines).ToNot(ContainSubstring("arn:aws"))
}
