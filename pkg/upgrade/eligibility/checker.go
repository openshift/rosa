/*
Copyright (c) 2026 Red Hat, Inc.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

  http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package eligibility

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	cmv1 "github.com/openshift-online/ocm-sdk-go/clustersmgmt/v1"

	"github.com/openshift/rosa/pkg/ocm"
)

var validVersion = regexp.MustCompile(`^\d+\.\d+(\.\d+(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?)?$`)

// isCrossMajor returns true when targetVersion has a different major number than clusterVersion.
func isCrossMajor(clusterVersion, targetVersion string) bool {
	if clusterVersion == "" || targetVersion == "" {
		return false
	}
	clusterMajor := strings.SplitN(clusterVersion, ".", 2)[0]
	targetMajor := strings.SplitN(targetVersion, ".", 2)[0]
	return clusterMajor != targetMajor
}

// crossMajorFinding returns an informational finding explaining the channel requirements for a cross-major upgrade.
func crossMajorFinding(clusterVersion, targetVersion string) Finding {
	targetMajor := strings.SplitN(targetVersion, ".", 2)[0]
	targetMinor := ""
	parts := strings.SplitN(targetVersion, ".", 3)
	if len(parts) >= 2 {
		targetMinor = parts[1]
	}

	channelHint := fmt.Sprintf("candidate-%s.%s", targetMajor, targetMinor)

	return Finding{
		Severity:   SeverityWarning,
		ReasonCode: ReasonCrossMajorUpgrade,
		Owner:      OwnerCustomer,
		Summary: fmt.Sprintf("Cross-major upgrade detected: %s \u2192 %s",
			strings.SplitN(clusterVersion, ".", 2)[0]+".x", targetMajor+".x"),
		Detail: fmt.Sprintf(
			"Upgrading across major versions requires the cluster to be subscribed to the target major's channel "+
				"(e.g., '%s'). Cross-major upgrade paths are only published in the candidate channel for the target major. "+
				"If the target version does not appear in available upgrades, it may not yet be enabled for ROSA HCP "+
				"in this environment.",
			channelHint),
		Action: fmt.Sprintf(
			"Confirm the target version is ROSA HCP-enabled, then re-run with --channel-group candidate "+
				"(which will query the '%s' Cincinnati channel). If the version still does not appear, "+
				"contact support or wait for the version to be enabled.",
			channelHint),
	}
}

// CheckAll runs the Day-1 OCM-side eligibility checks and returns a structured result.
// It does not require backplane or in-cluster access.
// channelGroup, when non-empty, checks upgrade availability in an alternative channel
// (e.g. "fast") without mutating the cluster. If empty, the cluster's current channel is used.
func CheckAll(ocmClient OCMClient, cluster *cmv1.Cluster, targetVersion, channelGroup string) (*Result, error) {
	if targetVersion != "" && !validVersion.MatchString(targetVersion) {
		return nil, fmt.Errorf(
			"invalid target version format %q: expected X.Y, X.Y.Z, or X.Y.Z-prerelease",
			targetVersion,
		)
	}

	clusterChannelGroup := ""
	if version := cluster.Version(); version != nil {
		clusterChannelGroup = version.ChannelGroup()
	}
	if channelGroup == "" {
		channelGroup = clusterChannelGroup
	}

	result := &Result{
		Cluster: ClusterInfo{
			ID:           cluster.ID(),
			Name:         cluster.Name(),
			Version:      cluster.OpenshiftVersion(),
			ChannelGroup: clusterChannelGroup,
			Region:       cluster.Region().ID(),
			State:        string(cluster.State()),
			Hypershift:   cluster.Hypershift().Enabled(),
		},
		TargetVersion: targetVersion,
		Eligible:      true,
		Findings:      []Finding{},
		EvaluatedAt:   time.Now().UTC(),
	}
	if channelGroup != clusterChannelGroup {
		result.RequestedChannelGroup = channelGroup
	}

	if result.Cluster.Hypershift {
		result.Cluster.Product = "ROSA HCP"
	} else {
		result.Cluster.Product = "ROSA Classic"
	}

	if err := checkClusterState(result, cluster); err != nil {
		return result, err
	}

	if err := checkVersionEOL(result, cluster); err != nil {
		return result, err
	}

	if err := checkLimitedSupport(result, ocmClient, cluster); err != nil {
		return result, err
	}

	if err := checkActiveUpgrades(result, ocmClient, cluster); err != nil {
		return result, err
	}

	if err := checkAvailableTargets(result, ocmClient, cluster, targetVersion, channelGroup); err != nil {
		return result, err
	}

	if targetVersion != "" || !result.atLatestVersion {
		if err := checkVersionGates(result, ocmClient, cluster, targetVersion); err != nil {
			return result, err
		}
	}

	return result, nil
}

// checkClusterState verifies the cluster is in 'ready' state.
func checkClusterState(result *Result, cluster *cmv1.Cluster) error {
	if cluster.State() != cmv1.ClusterStateReady {
		result.AddFinding(Finding{
			Severity:   SeverityBlocker,
			ReasonCode: ReasonClusterNotReady,
			Owner:      OwnerService,
			Summary:    fmt.Sprintf("Cluster state is '%s', not 'ready'", cluster.State()),
			Detail:     "The cluster must be in 'ready' state before an upgrade can be scheduled.",
			Action:     "Wait for the cluster to reach 'ready' state, or contact support if it is stuck.",
		})
	}
	return nil
}

const eolWarningDays = 60

// checkVersionEOL warns if the cluster's current version has passed or is approaching end of life,
// using the OCM-provided EndOfLifeTimestamp on the cluster's version object.
// These are warnings, not blockers — the fix in both cases is to upgrade.
func checkVersionEOL(result *Result, cluster *cmv1.Cluster) error {
	v := cluster.Version()
	if v == nil {
		return nil
	}
	eol, ok := v.GetEndOfLifeTimestamp()
	if !ok || eol.IsZero() {
		return nil
	}

	now := time.Now().UTC()
	if now.After(eol) {
		result.AddFinding(Finding{
			Severity:   SeverityWarning,
			ReasonCode: ReasonVersionEOL,
			Owner:      OwnerCustomer,
			Summary:    fmt.Sprintf("Cluster version %s has reached end of life (%s)", cluster.OpenshiftVersion(), eol.Format("2006-01-02")),
			Detail: fmt.Sprintf("Version %s reached end of life on %s and is no longer receiving updates. "+
				"The cluster may also have Limited Support applied.", cluster.OpenshiftVersion(), eol.Format("2006-01-02")),
			Action: "Schedule an upgrade to a supported version as soon as possible.",
		})
		return nil
	}

	daysUntilEOL := int(eol.Sub(now).Hours() / 24)
	if daysUntilEOL <= eolWarningDays {
		result.AddFinding(Finding{
			Severity:   SeverityWarning,
			ReasonCode: ReasonVersionApproachingEOL,
			Owner:      OwnerCustomer,
			Summary: fmt.Sprintf("Cluster version %s reaches end of life in %d day(s) (%s)",
				cluster.OpenshiftVersion(), daysUntilEOL, eol.Format("2006-01-02")),
			Detail: fmt.Sprintf("Version %s will reach end of life on %s. "+
				"After that date the cluster may enter Limited Support.", cluster.OpenshiftVersion(), eol.Format("2006-01-02")),
			Action: "Schedule an upgrade to a supported version before the end-of-life date.",
		})
	}

	return nil
}

var versionEOLPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bend of life\b`),
	regexp.MustCompile(`(?i)\bend of supported life\b`),
	regexp.MustCompile(`(?i)\beol\b`),
	regexp.MustCompile(`(?i)\bunsupported version\b`),
	regexp.MustCompile(`(?i)version is no longer supported`),
}

// isVersionEOLReason returns true if the LS reason indicates version end-of-life.
func isVersionEOLReason(reason *cmv1.LimitedSupportReason) bool {
	summary := reason.Summary()
	for _, re := range versionEOLPatterns {
		if re.MatchString(summary) {
			return true
		}
	}
	return false
}

// checkLimitedSupport queries LS reasons and classifies them as version-EOL (warning) or other (blocker).
func checkLimitedSupport(result *Result, ocmClient OCMClient, cluster *cmv1.Cluster) error {
	reasons, err := ocmClient.GetLimitedSupportReasons(cluster.ID())
	if err != nil {
		return fmt.Errorf("failed to check limited support reasons: %w", err)
	}

	if len(reasons) == 0 {
		return nil
	}

	var versionReasons, otherReasons []string
	hasVersionEOL := false
	hasOther := false

	for _, reason := range reasons {
		summary, _ := reason.GetSummary()
		line := fmt.Sprintf("  - %s", summary)
		if isVersionEOLReason(reason) {
			versionReasons = append(versionReasons, line)
			hasVersionEOL = true
		} else {
			otherReasons = append(otherReasons, line)
			hasOther = true
		}
	}

	if hasVersionEOL {
		result.AddFinding(Finding{
			Severity:   SeverityWarning,
			ReasonCode: ReasonLimitedSupportEOL,
			Owner:      OwnerCustomer,
			Summary:    fmt.Sprintf("Limited Support active due to version end-of-life (%d reason(s))", len(versionReasons)),
			Detail: fmt.Sprintf("The cluster is in Limited Support because its version has reached end of life. "+
				"Upgrading the cluster to a supported version will resolve this.\n\nReasons:\n%s",
				strings.Join(versionReasons, "\n")),
			Action: "Upgrade the cluster to a supported version. This Limited Support reason " +
				"will be automatically removed once the cluster is on a supported release.",
		})
	}

	if hasOther {
		result.AddFinding(Finding{
			Severity:   SeverityBlocker,
			ReasonCode: ReasonLimitedSupport,
			Owner:      OwnerCustomer,
			Summary:    fmt.Sprintf("Limited Support active — %d non-version reason(s)", len(otherReasons)),
			Detail: fmt.Sprintf("The cluster is in Limited Support for reasons unrelated to version end-of-life. "+
				"The console disables upgrade controls when this is active. The CLI may still accept "+
				"some operations, but they may fail during execution.\n\nReasons:\n%s",
				strings.Join(otherReasons, "\n")),
			Action: "Resolve the Limited Support reason(s) before scheduling an upgrade. " +
				"The console channel-edit and upgrade buttons will remain disabled until Limited Support is cleared.",
		})
	}

	return nil
}

// checkActiveUpgrades reports a blocker if an upgrade policy is already scheduled.
func checkActiveUpgrades(result *Result, ocmClient OCMClient, cluster *cmv1.Cluster) error {
	if cluster.Hypershift().Enabled() {
		return checkActiveUpgradesHypershift(result, ocmClient, cluster)
	}
	return checkActiveUpgradesClassic(result, ocmClient, cluster)
}

// checkActiveUpgradesClassic checks for an existing scheduled upgrade on a Classic cluster.
func checkActiveUpgradesClassic(result *Result, ocmClient OCMClient, cluster *cmv1.Cluster) error {
	policy, state, err := ocmClient.GetScheduledUpgrade(cluster.ID())
	if err != nil {
		return fmt.Errorf("failed to check active upgrade policies: %w", err)
	}
	if policy == nil {
		return nil
	}

	stateDesc := ""
	if state != nil {
		stateDesc = fmt.Sprintf(" (state: %s)", state.Value())
	}

	result.AddFinding(Finding{
		Severity:   SeverityBlocker,
		ReasonCode: ReasonUpgradeInFlight,
		Owner:      OwnerCustomer,
		Summary: fmt.Sprintf("Upgrade already scheduled to version %s on %s%s",
			policy.Version(), policy.NextRun().Format("2006-01-02 15:04 MST"), stateDesc),
		Detail: "Only one upgrade policy can be active at a time. Cancel the existing upgrade before scheduling a new one.",
		Action: fmt.Sprintf("rosa delete upgrade -c %s", cluster.ID()),
	})

	return nil
}

// checkActiveUpgradesHypershift checks for active upgrade policies on an HCP cluster.
func checkActiveUpgradesHypershift(result *Result, ocmClient OCMClient, cluster *cmv1.Cluster) error {
	policies, err := ocmClient.GetUpgradePolicies(cluster.ID())
	if err != nil {
		return fmt.Errorf("failed to check active upgrade policies: %w", err)
	}

	for _, policy := range policies {
		if policy.NextRun().IsZero() {
			continue
		}
		result.AddFinding(Finding{
			Severity:   SeverityBlocker,
			ReasonCode: ReasonUpgradeInFlight,
			Owner:      OwnerCustomer,
			Summary: fmt.Sprintf("Upgrade already scheduled: type=%s version=%s on %s",
				policy.UpgradeType(), policy.Version(), policy.NextRun().Format("2006-01-02 15:04 MST")),
			Detail: "An upgrade policy is already active. Cancel or wait for it to complete before scheduling a new one.",
			Action: fmt.Sprintf("rosa delete upgrade -c %s", cluster.ID()),
		})
	}

	return nil
}

// checkAvailableTargets verifies upgrade targets exist and, if specified, that the target version is among them.
// When channelGroup matches the cluster's current channel, it reads from the cluster object directly.
// When channelGroup differs, it queries OCM for the alternative channel — a non-destructive preview
// that avoids the need to mutate the cluster (rosa edit cluster --channel) just to check availability.
func checkAvailableTargets(result *Result, ocmClient OCMClient, cluster *cmv1.Cluster, targetVersion, channelGroup string) error {
	var available []string

	clusterChannelGroup := cluster.Version().ChannelGroup()
	if channelGroup != "" && channelGroup != clusterChannelGroup {
		product := ""
		if cluster.Hypershift().Enabled() {
			product = ocm.HcpProduct
		}
		versionID := ocm.CreateVersionID(cluster.OpenshiftVersion(), channelGroup)
		var err error
		available, err = ocmClient.GetAvailableUpgradesWithProduct(product, versionID)
		if err != nil {
			return fmt.Errorf("failed to check available upgrades in '%s' channel: %w", channelGroup, err)
		}
	} else {
		available = ocm.GetAvailableUpgradesByCluster(cluster)
		channelGroup = clusterChannelGroup
	}

	result.AvailableUpgrades = available

	if len(available) == 0 {
		if targetVersion != "" {
			f := Finding{
				Severity:   SeverityBlocker,
				ReasonCode: ReasonTargetNotAvailable,
				Owner:      OwnerCustomer,
				Summary:    fmt.Sprintf("Requested version %s is not available — no upgrade targets exist in '%s' channel", targetVersion, channelGroup),
				Detail: fmt.Sprintf("The cluster is on %s and no upgrade targets exist in the '%s' channel.",
					cluster.OpenshiftVersion(), channelGroup),
				Action: "Verify the target version exists for this channel group, or switch " +
					"to a different channel group (e.g., fast or candidate).",
			}
			result.AddFinding(f)
			if isCrossMajor(cluster.OpenshiftVersion(), targetVersion) {
				result.AddFinding(crossMajorFinding(cluster.OpenshiftVersion(), targetVersion))
			}
			return nil
		}
		result.atLatestVersion = true
		result.AddFinding(Finding{
			Severity:   SeverityOK,
			ReasonCode: ReasonAtLatestVersion,
			Summary: fmt.Sprintf("Already on the latest version (%s) in the '%s' channel",
				cluster.OpenshiftVersion(), channelGroup),
			Detail: "There are no newer versions available in this channel group. " +
				"This is expected if the cluster is up to date.",
			Action: "No action needed. To access newer versions, consider switching to " +
				"a different channel group (e.g., fast or candidate).",
		})
		return nil
	}

	if targetVersion != "" {
		found := false
		for _, v := range available {
			if v == targetVersion {
				found = true
				break
			}
			// X.Y (minor-only) target matches any stable patch release with that prefix.
			// Prerelease versions (e.g. 4.19.0-rc.2) are excluded so a minor-only request
			// does not silently match a candidate build.
			if strings.Count(targetVersion, ".") == 1 && strings.HasPrefix(v, targetVersion+".") && !strings.Contains(v, "-") {
				found = true
				break
			}
		}
		if !found {
			result.AddFinding(Finding{
				Severity:   SeverityBlocker,
				ReasonCode: ReasonTargetNotAvailable,
				Owner:      OwnerCustomer,
				Summary:    fmt.Sprintf("Requested version %s is not in the available targets for '%s' channel", targetVersion, channelGroup),
				Detail:     fmt.Sprintf("Available versions in '%s': %s", channelGroup, strings.Join(available, ", ")),
				Action: "Choose one of the available target versions, or check whether " +
					"version gate agreements are blocking this target.",
			})
			if isCrossMajor(cluster.OpenshiftVersion(), targetVersion) {
				result.AddFinding(crossMajorFinding(cluster.OpenshiftVersion(), targetVersion))
			}
		}
	}

	return nil
}

// checkVersionGates evaluates version gate agreements for minor-version transitions.
func checkVersionGates(result *Result, ocmClient OCMClient, cluster *cmv1.Cluster, targetVersion string) error {
	targetMinor := targetVersion
	if targetMinor == "" {
		// Derive the next minor from current version
		parts := strings.SplitN(cluster.OpenshiftVersion(), ".", 3)
		if len(parts) >= 2 {
			major := parts[0]
			minor := parts[1]
			var minorInt int
			if _, err := fmt.Sscanf(minor, "%d", &minorInt); err == nil {
				targetMinor = fmt.Sprintf("%s.%d", major, minorInt+1)
			}
		}
	} else {
		// Extract major.minor from full version
		parts := strings.SplitN(targetVersion, ".", 3)
		if len(parts) >= 2 {
			targetMinor = parts[0] + "." + parts[1]
		}
	}

	if targetMinor == "" {
		return nil
	}

	// Gates guard minor-version transitions only; skip for z-stream upgrades
	curParts := strings.SplitN(cluster.OpenshiftVersion(), ".", 3)
	if len(curParts) >= 2 && targetMinor == curParts[0]+"."+curParts[1] {
		return nil
	}

	allGates, err := ocmClient.ListAllOcpGates(targetMinor)
	if err != nil {
		return fmt.Errorf("failed to list version gates for %s: %w", targetMinor, err)
	}

	if len(allGates) == 0 {
		return nil
	}

	// Get existing gate agreements for this cluster
	agreements, err := getGateAgreements(ocmClient, cluster.ID())
	if err != nil {
		return fmt.Errorf("failed to get gate agreements: %w", err)
	}

	ackedGateIDs := make(map[string]bool)
	for _, a := range agreements {
		if gate, ok := a.GetVersionGate(); ok {
			ackedGateIDs[gate.ID()] = true
		}
	}

	clusterCreation := cluster.CreationTimestamp()

	_, isSTS := cluster.AWS().STS().GetRoleARN()
	isGCP := cluster.CloudProvider() != nil && cluster.CloudProvider().ID() == "gcp"

	var unackedGates []GateDetail
	for _, gate := range allGates {
		if gate.STSOnly() && !isSTS {
			continue
		}
		if strings.Contains(gate.Label(), "gate-wif") && !isGCP {
			continue
		}

		gd := GateDetail{
			ID:               gate.ID(),
			Description:      gate.Description(),
			WarningMessage:   gate.WarningMessage(),
			DocumentationURL: gate.DocumentationURL(),
			STSOnly:          gate.STSOnly(),
		}

		if ackedGateIDs[gate.ID()] {
			gd.Acknowledged = true
			result.Gates = append(result.Gates, gd)
			continue
		}

		// Implicit acknowledgement: clusters created before a gate was introduced
		// are considered to have satisfied that gate without an explicit agreement.
		// This does NOT apply for cross-major upgrades: a cluster on 4.x will always
		// predate 5.0 gates, so skipping the check would auto-ack gates that require
		// explicit acknowledgement for the new major version.
		crossMajorTarget := isCrossMajor(cluster.OpenshiftVersion(), targetVersion)
		gateCreation := gate.CreationTimestamp()
		if !crossMajorTarget && !gateCreation.IsZero() && !clusterCreation.IsZero() && clusterCreation.Before(gateCreation) {
			gd.Acknowledged = true
			result.Gates = append(result.Gates, gd)
			continue
		}

		gd.Acknowledged = false
		unackedGates = append(unackedGates, gd)
		result.Gates = append(result.Gates, gd)
	}

	if len(unackedGates) > 0 {
		var gateLines []string
		for _, g := range unackedGates {
			line := fmt.Sprintf("  - %s", g.Description)
			if g.STSOnly {
				line += " (STS-only)"
			}
			if g.DocumentationURL != "" {
				line += fmt.Sprintf("\n    Docs: %s", g.DocumentationURL)
			}
			gateLines = append(gateLines, line)
		}

		result.AddFinding(Finding{
			Severity:   SeverityBlocker,
			ReasonCode: ReasonGateUnacked,
			Owner:      OwnerCustomer,
			Summary:    fmt.Sprintf("Version gates for %s not acknowledged — %d gate(s)", targetMinor, len(unackedGates)),
			Detail: fmt.Sprintf(
				"The following gate(s) must be acknowledged before the target is visible:\n\n%s",
				strings.Join(gateLines, "\n")),
			Action: fmt.Sprintf(
				"rosa upgrade cluster -c %s --version <target> "+
					"(the CLI will prompt for gate acknowledgements during scheduling)",
				cluster.ID()),
		})
	}

	return nil
}

// getGateAgreements returns the gate agreements recorded for a cluster.
func getGateAgreements(ocmClient OCMClient, clusterID string) ([]*cmv1.VersionGateAgreement, error) {
	return ocmClient.ListGateAgreements(clusterID)
}
