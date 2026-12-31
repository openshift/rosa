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
	"testing"
	"time"

	cmv1 "github.com/openshift-online/ocm-sdk-go/clustersmgmt/v1"
)

// mockOCMClient implements OCMClient for testing.
// Available upgrades are set on the cluster builder (cluster.Version().AvailableUpgrades())
// for same-channel checks, or via crossChannelUpgrades for cross-channel checks.
type mockOCMClient struct {
	limitedSupportReasons []*cmv1.LimitedSupportReason
	scheduledPolicy       *cmv1.UpgradePolicy
	scheduledState        *cmv1.UpgradePolicyState
	upgradePolicies       []*cmv1.UpgradePolicy
	gates                 []*cmv1.VersionGate
	gateAgreements        []*cmv1.VersionGateAgreement
	crossChannelUpgrades  []string
	err                   error
}

func (m *mockOCMClient) GetLimitedSupportReasons(string) ([]*cmv1.LimitedSupportReason, error) {
	return m.limitedSupportReasons, m.err
}

func (m *mockOCMClient) GetScheduledUpgrade(string) (*cmv1.UpgradePolicy, *cmv1.UpgradePolicyState, error) {
	return m.scheduledPolicy, m.scheduledState, m.err
}

func (m *mockOCMClient) GetUpgradePolicies(string) ([]*cmv1.UpgradePolicy, error) {
	return m.upgradePolicies, m.err
}

func (m *mockOCMClient) GetAvailableUpgradesWithProduct(_, _ string) ([]string, error) {
	return m.crossChannelUpgrades, m.err
}

func (m *mockOCMClient) ListAllOcpGates(string) ([]*cmv1.VersionGate, error) {
	return m.gates, m.err
}

func (m *mockOCMClient) ListGateAgreements(string) ([]*cmv1.VersionGateAgreement, error) {
	return m.gateAgreements, m.err
}

// --- helpers ---

// mustBuildCluster builds a cluster from the given builder and panics on error.
func mustBuildCluster(b *cmv1.ClusterBuilder) *cmv1.Cluster {
	c, err := b.Build()
	if err != nil {
		panic(err)
	}
	return c
}

func readyHCPCluster(version, channelGroup string, availableUpgrades ...string) *cmv1.Cluster {
	v := cmv1.NewVersion().ID("openshift-v" + version).ChannelGroup(channelGroup)
	if len(availableUpgrades) > 0 {
		v = v.AvailableUpgrades(availableUpgrades...)
	}
	return mustBuildCluster(
		cmv1.NewCluster().
			ID("test-cluster-id").
			Name("test-cluster").
			State(cmv1.ClusterStateReady).
			OpenshiftVersion(version).
			Version(v).
			Region(cmv1.NewCloudRegion().ID("us-east-1")).
			Hypershift(cmv1.NewHypershift().Enabled(true)).
			CreationTimestamp(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
	)
}

func readyClassicCluster(version, channelGroup string, availableUpgrades ...string) *cmv1.Cluster {
	v := cmv1.NewVersion().ID("openshift-v" + version).ChannelGroup(channelGroup)
	if len(availableUpgrades) > 0 {
		v = v.AvailableUpgrades(availableUpgrades...)
	}
	return mustBuildCluster(
		cmv1.NewCluster().
			ID("test-cluster-id").
			Name("test-cluster").
			State(cmv1.ClusterStateReady).
			OpenshiftVersion(version).
			Version(v).
			Region(cmv1.NewCloudRegion().ID("us-east-1")).
			Hypershift(cmv1.NewHypershift().Enabled(false)).
			CreationTimestamp(time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)),
	)
}

// mustBuildLS builds a LimitedSupportReason with the given summary and panics on error.
func mustBuildLS(summary string) *cmv1.LimitedSupportReason {
	ls, err := cmv1.NewLimitedSupportReason().ID("ls-1").Summary(summary).Build()
	if err != nil {
		panic(err)
	}
	return ls
}

// mustBuildGate builds a VersionGate with the given attributes and panics on error.
func mustBuildGate(id, description string, stsOnly bool, createdAt time.Time) *cmv1.VersionGate {
	g, err := cmv1.NewVersionGate().
		ID(id).
		Description(description).
		STSOnly(stsOnly).
		CreationTimestamp(createdAt).
		Build()
	if err != nil {
		panic(err)
	}
	return g
}

// mustBuildGateWithLabel builds a VersionGate with a label field and panics on error.
func mustBuildGateWithLabel(id, description, label string, stsOnly bool, createdAt time.Time) *cmv1.VersionGate {
	g, err := cmv1.NewVersionGate().
		ID(id).
		Description(description).
		Label(label).
		STSOnly(stsOnly).
		CreationTimestamp(createdAt).
		Build()
	if err != nil {
		panic(err)
	}
	return g
}

// mustBuildGateAgreement builds a VersionGateAgreement for the given gate ID and panics on error.
func mustBuildGateAgreement(gateID string) *cmv1.VersionGateAgreement {
	a, err := cmv1.NewVersionGateAgreement().
		ID("agree-1").
		VersionGate(cmv1.NewVersionGate().ID(gateID)).
		Build()
	if err != nil {
		panic(err)
	}
	return a
}

// mustBuildUpgradePolicy builds an UpgradePolicy with the given version and next-run time and panics on error.
func mustBuildUpgradePolicy(version string, nextRun time.Time) *cmv1.UpgradePolicy {
	p, err := cmv1.NewUpgradePolicy().
		ID("policy-1").
		Version(version).
		NextRun(nextRun).
		UpgradeType("OSD").
		Build()
	if err != nil {
		panic(err)
	}
	return p
}

// assertFinding fails the test if no finding with the given code and severity is present in the result.
func assertFinding(t *testing.T, result *Result, code ReasonCode, severity Severity) {
	t.Helper()
	for _, f := range result.Findings {
		if f.ReasonCode == code && f.Severity == severity {
			return
		}
	}
	codes := make([]string, len(result.Findings))
	for i, f := range result.Findings {
		codes[i] = string(f.ReasonCode) + ":" + string(f.Severity)
	}
	t.Errorf("expected finding %s:%s, got findings: %v", code, severity, codes)
}

// assertNoBlockers fails the test if the result contains any blocker-severity findings.
func assertNoBlockers(t *testing.T, result *Result) {
	t.Helper()
	if !result.Eligible {
		codes := make([]string, 0)
		for _, f := range result.Findings {
			if f.Severity == SeverityBlocker {
				codes = append(codes, string(f.ReasonCode))
			}
		}
		t.Errorf("expected eligible, got blockers: %v", codes)
	}
}

// =============================================================================
// CATEGORY A: Gate/ack/path disagreement between surfaces
// =============================================================================

// OHSS-52583: No upgrade path visible despite Cincinnati showing one.
// OCM version gates + in-cluster admin-acks both unacknowledged.
// POC catches: YES — GATE_UNACKED
func TestOHSS52583_GateUnacknowledged(t *testing.T) {
	// Cluster created AFTER the gate — must explicitly ack
	cluster := mustBuildCluster(
		cmv1.NewCluster().
			ID("test-cluster-id").
			Name("test-cluster").
			State(cmv1.ClusterStateReady).
			OpenshiftVersion("4.17.33").
			Version(cmv1.NewVersion().ID("openshift-v4.17.33").ChannelGroup("stable").
				AvailableUpgrades("4.18.12")).
			Region(cmv1.NewCloudRegion().ID("us-east-1")).
			Hypershift(cmv1.NewHypershift().Enabled(true)).
			CreationTimestamp(time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)),
	)

	// Gate was created BEFORE the cluster
	gate := mustBuildGate("gate-418-api", "Kubernetes API removals in 4.18", false,
		time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC))

	mock := &mockOCMClient{
		gates:          []*cmv1.VersionGate{gate},
		gateAgreements: []*cmv1.VersionGateAgreement{},
	}

	result, err := CheckAll(mock, cluster, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.Eligible {
		t.Error("expected NOT eligible")
	}
	assertFinding(t, result, ReasonGateUnacked, SeverityBlocker)
}

// OHSS-58695: Upgrade stalled — API removals ack not provided.
// Same pattern as 52583 but with explicit target version.
// POC catches: YES — GATE_UNACKED
func TestOHSS58695_GateUnackedWithTarget(t *testing.T) {
	// Cluster created AFTER the gate
	cluster := mustBuildCluster(
		cmv1.NewCluster().
			ID("test-cluster-id").
			Name("test-cluster").
			State(cmv1.ClusterStateReady).
			OpenshiftVersion("4.17.33").
			Version(cmv1.NewVersion().ID("openshift-v4.17.33").ChannelGroup("stable").
				AvailableUpgrades("4.18.12")).
			Region(cmv1.NewCloudRegion().ID("us-east-1")).
			Hypershift(cmv1.NewHypershift().Enabled(true)).
			CreationTimestamp(time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)),
	)

	gate := mustBuildGate("gate-418-api", "API removals acknowledgement for 4.18", false,
		time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC))

	mock := &mockOCMClient{
		gates:          []*cmv1.VersionGate{gate},
		gateAgreements: []*cmv1.VersionGateAgreement{},
	}

	result, err := CheckAll(mock, cluster, "4.18.12", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.Eligible {
		t.Error("expected NOT eligible")
	}
	assertFinding(t, result, ReasonGateUnacked, SeverityBlocker)
}

// OHSS-52604: spec.pausedUntil set by Terraform, opaque OCM error.
// POC catches: NO (Day 2) — pausedUntil is in-cluster state, not exposed via OCM API.
// This test verifies the POC does NOT false-positive on this case.
func TestOHSS52604_PausedUntilNotDetectable(t *testing.T) {
	cluster := readyHCPCluster("4.19.20", "stable", "4.19.23")

	mock := &mockOCMClient{}

	result, err := CheckAll(mock, cluster, "4.19.23", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// POC reports eligible because it can't see pausedUntil — this is a known Day 2 gap
	assertNoBlockers(t, result)
}

// OHSS-55966: MUO stuck at StartedNotificationSent.
// POC catches: NO (Day 2) — MUO controller state is in-cluster only.
// But if there was an active upgrade policy, the POC would catch that.
func TestOHSS55966_MUOStuckDetectsActivePolicy(t *testing.T) {
	cluster := readyClassicCluster("4.17.33", "stable", "4.18.12")

	policy := mustBuildUpgradePolicy("4.18.12", time.Now().Add(-2*time.Hour))

	state, _ := cmv1.NewUpgradePolicyState().Value("started").Build()

	mock := &mockOCMClient{
		scheduledPolicy: policy,
		scheduledState:  state,
	}

	result, err := CheckAll(mock, cluster, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertFinding(t, result, ReasonUpgradeInFlight, SeverityBlocker)
}

// OHSS-52268: CLI and OCM reported conflicting upgrade state.
// POC catches: PARTIAL — detects active upgrade policy, but not the surface disagreement itself.
func TestOHSS52268_ConflictingState(t *testing.T) {
	cluster := readyClassicCluster("4.17.33", "stable", "4.18.12")

	policy := mustBuildUpgradePolicy("4.18.12", time.Now().Add(-1*time.Hour))

	mock := &mockOCMClient{
		scheduledPolicy: policy,
	}

	result, err := CheckAll(mock, cluster, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertFinding(t, result, ReasonUpgradeInFlight, SeverityBlocker)
}

// =============================================================================
// CATEGORY B: Limited Support / console-CLI behavioral split
// =============================================================================

// OHSS-57359: Console Save disabled, CLI succeeds. Limited Support active.
// POC catches: YES — LIMITED_SUPPORT
func TestOHSS57359_LimitedSupportBlocks(t *testing.T) {
	cluster := readyClassicCluster("4.17.33", "stable", "4.17.34")

	mock := &mockOCMClient{
		limitedSupportReasons: []*cmv1.LimitedSupportReason{
			mustBuildLS("Network egress blocked — customer VPC has no route to required endpoints"),
		},
	}

	result, err := CheckAll(mock, cluster, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.Eligible {
		t.Error("expected NOT eligible")
	}
	assertFinding(t, result, ReasonLimitedSupport, SeverityBlocker)
}

// Version EOL Limited Support should be WARNING, not BLOCKER.
// Matt's feedback: if LS reason is "version is EOL", blocking upgrade is circular.
func TestLimitedSupport_VersionEOL_IsWarning(t *testing.T) {
	cluster := readyClassicCluster("4.14.1", "stable", "4.14.77")

	mock := &mockOCMClient{
		limitedSupportReasons: []*cmv1.LimitedSupportReason{
			mustBuildLS("Cluster version has reached end of supported life cycle"),
		},
	}

	result, err := CheckAll(mock, cluster, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Version EOL LS should NOT block — upgrading IS the fix
	assertNoBlockers(t, result)
	assertFinding(t, result, ReasonLimitedSupportEOL, SeverityWarning)
}

// Mixed LS: version EOL (WARNING) + network issue (BLOCKER).
func TestLimitedSupport_MixedEOLAndOther(t *testing.T) {
	cluster := readyClassicCluster("4.14.1", "stable", "4.14.77")

	mock := &mockOCMClient{
		limitedSupportReasons: []*cmv1.LimitedSupportReason{
			mustBuildLS("Cluster version has reached end of supported life cycle"),
			mustBuildLS("Network egress blocked — customer VPC has no route to required endpoints"),
		},
	}

	result, err := CheckAll(mock, cluster, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Network LS blocks, but version EOL is just a warning
	if result.Eligible {
		t.Error("expected NOT eligible due to network LS")
	}
	assertFinding(t, result, ReasonLimitedSupportEOL, SeverityWarning)
	assertFinding(t, result, ReasonLimitedSupport, SeverityBlocker)
}

// Only version EOL LS — cluster should still be eligible to upgrade.
func TestLimitedSupport_OnlyEOL_StillEligible(t *testing.T) {
	cluster := readyClassicCluster("4.14.1", "stable", "4.14.77")

	mock := &mockOCMClient{
		limitedSupportReasons: []*cmv1.LimitedSupportReason{
			mustBuildLS("Cluster version has reached end of life"),
		},
	}

	result, err := CheckAll(mock, cluster, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertNoBlockers(t, result)
	if !result.Eligible {
		t.Error("expected eligible — version EOL LS should not block upgrade")
	}
}

// VERSION_EOL: cluster version has passed its OCM EndOfLifeTimestamp → warning, still eligible.
func TestVersionEOL(t *testing.T) {
	pastEOL := time.Now().UTC().AddDate(0, 0, -1)
	v := cmv1.NewVersion().
		ID("openshift-v4.13.55").
		ChannelGroup("stable").
		AvailableUpgrades("4.14.1").
		EndOfLifeTimestamp(pastEOL)
	cluster := mustBuildCluster(
		cmv1.NewCluster().
			ID("test-cluster-id").
			Name("test-cluster").
			State(cmv1.ClusterStateReady).
			OpenshiftVersion("4.13.55").
			Version(v).
			Region(cmv1.NewCloudRegion().ID("us-east-1")).
			Hypershift(cmv1.NewHypershift().Enabled(false)).
			CreationTimestamp(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
	)

	result, err := CheckAll(&mockOCMClient{}, cluster, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertNoBlockers(t, result)
	if !result.Eligible {
		t.Error("expected eligible — VERSION_EOL is a warning, not a blocker")
	}
	assertFinding(t, result, ReasonVersionEOL, SeverityWarning)
}

// VERSION_APPROACHING_EOL: EOL within eolWarningDays → warning, still eligible.
func TestVersionApproachingEOL(t *testing.T) {
	soonEOL := time.Now().UTC().AddDate(0, 0, eolWarningDays-1)
	v := cmv1.NewVersion().
		ID("openshift-v4.20.49").
		ChannelGroup("stable").
		AvailableUpgrades("4.21.1").
		EndOfLifeTimestamp(soonEOL)
	cluster := mustBuildCluster(
		cmv1.NewCluster().
			ID("test-cluster-id").
			Name("test-cluster").
			State(cmv1.ClusterStateReady).
			OpenshiftVersion("4.20.49").
			Version(v).
			Region(cmv1.NewCloudRegion().ID("us-east-1")).
			Hypershift(cmv1.NewHypershift().Enabled(false)).
			CreationTimestamp(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
	)

	result, err := CheckAll(&mockOCMClient{}, cluster, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertNoBlockers(t, result)
	if !result.Eligible {
		t.Error("expected eligible — VERSION_APPROACHING_EOL is a warning, not a blocker")
	}
	assertFinding(t, result, ReasonVersionApproachingEOL, SeverityWarning)
}

// No EOL finding when EOL is well in the future (beyond eolWarningDays).
func TestVersionEOL_NotTriggeredWhenFarOff(t *testing.T) {
	futureEOL := time.Now().UTC().AddDate(0, 0, eolWarningDays+10)
	v := cmv1.NewVersion().
		ID("openshift-v4.22.25").
		ChannelGroup("stable").
		EndOfLifeTimestamp(futureEOL)
	cluster := mustBuildCluster(
		cmv1.NewCluster().
			ID("test-cluster-id").
			Name("test-cluster").
			State(cmv1.ClusterStateReady).
			OpenshiftVersion("4.22.25").
			Version(v).
			Region(cmv1.NewCloudRegion().ID("us-east-1")).
			Hypershift(cmv1.NewHypershift().Enabled(false)).
			CreationTimestamp(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
	)

	result, err := CheckAll(&mockOCMClient{}, cluster, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	for _, f := range result.Findings {
		if f.ReasonCode == ReasonVersionEOL || f.ReasonCode == ReasonVersionApproachingEOL {
			t.Errorf("unexpected EOL finding when EOL is %d+ days away", eolWarningDays+10)
		}
	}
}

// =============================================================================
// CATEGORY C: RBAC/permission drift
// =============================================================================

// OHSS-58345: dedicated-admin missing UpgradeConfig aggregate ClusterRoles.
// POC catches: NO (Day 2) — requires in-cluster RBAC check via backplane.
func TestOHSS58345_RBACDriftNotDetectable(t *testing.T) {
	cluster := readyClassicCluster("4.17.33", "stable", "4.17.34")

	mock := &mockOCMClient{}

	result, err := CheckAll(mock, cluster, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// POC reports eligible — RBAC drift is invisible from OCM
	assertNoBlockers(t, result)
}

// =============================================================================
// CATEGORY D: Service-owned gate, no customer repair path
// =============================================================================

// OHSS-58084: Boot image skew gate, customer can't repair on OSD GCP.
// POC catches: NO (Day 2) — ClusterBootImageSkewError is an in-cluster condition.
func TestOHSS58084_BootImageSkewNotDetectable(t *testing.T) {
	cluster := readyClassicCluster("4.14.1", "eus", "4.14.77")

	mock := &mockOCMClient{}

	result, err := CheckAll(mock, cluster, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertNoBlockers(t, result)
}

// OHSS-58032: WifConfig 404, scheduling fails silently.
// POC catches: NO (Day 2) — WifConfig validation is in OCM console, not in CLI/API.
func TestOHSS58032_WifConfigNotDetectable(t *testing.T) {
	cluster := readyHCPCluster("4.17.33", "stable", "4.17.34")

	mock := &mockOCMClient{}

	result, err := CheckAll(mock, cluster, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertNoBlockers(t, result)
}

// =============================================================================
// CATEGORY E: Customer config invalid, not validated pre-flight
// =============================================================================

// OHSS-53365: Pull secret mismatch causes upgrade to cancel at Pre-Health Check.
// POC catches: NO (Day 2) — requires in-cluster pull secret validation.
func TestOHSS53365_PullSecretNotDetectable(t *testing.T) {
	cluster := readyClassicCluster("4.18.6", "stable", "4.18.31")

	mock := &mockOCMClient{}

	result, err := CheckAll(mock, cluster, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertNoBlockers(t, result)
}

// OHSS-56299: Invalid ClusterAutoscaler utilizationThreshold: 0.
// POC catches: NO (Day 3) — requires CLI input validation enhancement.
func TestOHSS56299_InvalidAutoscalerNotDetectable(t *testing.T) {
	cluster := readyClassicCluster("4.18.10", "stable", "4.18.31")

	mock := &mockOCMClient{}

	result, err := CheckAll(mock, cluster, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertNoBlockers(t, result)
}

// OHSS-53041: Incompatible cluster-logging operator blocked y-stream upgrade.
// POC catches: NO (Day 2) — IncompatibleOperatorsInstalled is in-cluster condition.
func TestOHSS53041_IncompatibleOperatorNotDetectable(t *testing.T) {
	cluster := readyHCPCluster("4.18.20", "stable", "4.19.10")

	mock := &mockOCMClient{}

	result, err := CheckAll(mock, cluster, "4.19.10", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Gates might fire, but the operator incompatibility is invisible from OCM
	// Just verify there's no false finding about operators
	for _, f := range result.Findings {
		if f.ReasonCode == "INCOMPATIBLE_OPERATOR" {
			t.Error("unexpected INCOMPATIBLE_OPERATOR finding — this is a Day 2 check")
		}
	}
}

// OHSS-55964: Misconfigured console plugins blocked CVO.
// POC catches: NO (Day 2) — in-cluster CVO state.
func TestOHSS55964_ConsolePluginsNotDetectable(t *testing.T) {
	cluster := readyClassicCluster("4.18.20", "stable", "4.18.31")

	mock := &mockOCMClient{}

	result, err := CheckAll(mock, cluster, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertNoBlockers(t, result)
}

// OHSS-54695: "found 2 critical alerts" — specific alerts not named.
// POC catches: NO (Day 2) — MUO pre-health check is in-cluster.
func TestOHSS54695_CriticalAlertsNotDetectable(t *testing.T) {
	cluster := readyClassicCluster("4.18.10", "stable", "4.18.31")

	mock := &mockOCMClient{}

	result, err := CheckAll(mock, cluster, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertNoBlockers(t, result)
}

// =============================================================================
// CATEGORY F: Cloud infrastructure / access blocking upgrade
// =============================================================================

// OHSS-52380: Workers can't reach quay.io, no VPC egress route.
// POC catches: NO (Day 3) — requires cloud API / network check.
func TestOHSS52380_NoEgressNotDetectable(t *testing.T) {
	cluster := readyHCPCluster("4.17.33", "stable", "4.17.34")

	mock := &mockOCMClient{}

	result, err := CheckAll(mock, cluster, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertNoBlockers(t, result)
}

// OHSS-54291: SCP enforcing IMDSv2 conflicts with httpTokens:optional.
// POC catches: NO (Day 3) — requires cloud SCP/policy check.
func TestOHSS54291_IMDSv2ConflictNotDetectable(t *testing.T) {
	cluster := readyHCPCluster("4.17.33", "stable", "4.17.34")

	mock := &mockOCMClient{}

	result, err := CheckAll(mock, cluster, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertNoBlockers(t, result)
}

// OHSS-57568: Invalid cloud configuration, SRE can't access cloud console.
// POC catches: NO (Day 3) — requires cloud permission check.
func TestOHSS57568_CloudConfigNotDetectable(t *testing.T) {
	cluster := readyHCPCluster("4.17.33", "stable", "4.17.34")

	mock := &mockOCMClient{}

	result, err := CheckAll(mock, cluster, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertNoBlockers(t, result)
}

// =============================================================================
// CATEGORY G: Pre-existing cluster state blocking upgrade
// =============================================================================

// OHSS-54944: Degraded node, DNS operator stuck.
// POC catches: NO (Day 2) — requires in-cluster node/operator health check.
func TestOHSS54944_DegradedNodeNotDetectable(t *testing.T) {
	cluster := readyClassicCluster("4.18.10", "stable", "4.18.31")

	mock := &mockOCMClient{}

	result, err := CheckAll(mock, cluster, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertNoBlockers(t, result)
}

// OHSS-52328: GPU NodePool upgrade InstanceProvisionFailed — AWS quota exhausted.
// POC catches: NO (Day 3) — requires cloud quota check.
func TestOHSS52328_GPUQuotaNotDetectable(t *testing.T) {
	cluster := readyHCPCluster("4.17.33", "stable", "4.17.34")

	mock := &mockOCMClient{}

	result, err := CheckAll(mock, cluster, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertNoBlockers(t, result)
}

// =============================================================================
// CROSS-CUTTING: Version gate edge cases
// =============================================================================

// Implicit gate acknowledgement: cluster created BEFORE gate, should be auto-acked.
func TestGateImplicitAck_ClusterCreatedBeforeGate(t *testing.T) {
	cluster := mustBuildCluster(
		cmv1.NewCluster().
			ID("old-cluster").
			Name("old-cluster").
			State(cmv1.ClusterStateReady).
			OpenshiftVersion("4.17.33").
			Version(cmv1.NewVersion().ID("openshift-v4.17.33").ChannelGroup("stable").
				AvailableUpgrades("4.18.12")).
			Region(cmv1.NewCloudRegion().ID("us-east-1")).
			Hypershift(cmv1.NewHypershift().Enabled(true)).
			CreationTimestamp(time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)),
	)

	// Gate was created AFTER the cluster
	gate := mustBuildGate("gate-418", "API removals in 4.18", false,
		time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC))

	mock := &mockOCMClient{
		gates:          []*cmv1.VersionGate{gate},
		gateAgreements: []*cmv1.VersionGateAgreement{},
	}

	result, err := CheckAll(mock, cluster, "4.18.12", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Gate should be implicitly acknowledged
	assertNoBlockers(t, result)
	if len(result.Gates) != 1 || !result.Gates[0].Acknowledged {
		t.Error("expected gate to be implicitly acknowledged")
	}
}

// Gate NOT implicitly acked: cluster created AFTER gate.
func TestGateNotImplicitAck_ClusterCreatedAfterGate(t *testing.T) {
	cluster := mustBuildCluster(
		cmv1.NewCluster().
			ID("new-cluster").
			Name("new-cluster").
			State(cmv1.ClusterStateReady).
			OpenshiftVersion("4.17.33").
			Version(cmv1.NewVersion().ID("openshift-v4.17.33").ChannelGroup("stable").
				AvailableUpgrades("4.18.12")).
			Region(cmv1.NewCloudRegion().ID("us-east-1")).
			Hypershift(cmv1.NewHypershift().Enabled(true)).
			CreationTimestamp(time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)),
	)

	// Gate was created BEFORE the cluster
	gate := mustBuildGate("gate-418", "API removals in 4.18", false,
		time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC))

	mock := &mockOCMClient{
		gates:          []*cmv1.VersionGate{gate},
		gateAgreements: []*cmv1.VersionGateAgreement{},
	}

	result, err := CheckAll(mock, cluster, "4.18.12", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertFinding(t, result, ReasonGateUnacked, SeverityBlocker)
}

// Explicit gate agreement overrides implicit logic.
func TestGateExplicitAck(t *testing.T) {
	cluster := mustBuildCluster(
		cmv1.NewCluster().
			ID("new-cluster").
			Name("new-cluster").
			State(cmv1.ClusterStateReady).
			OpenshiftVersion("4.17.33").
			Version(cmv1.NewVersion().ID("openshift-v4.17.33").ChannelGroup("stable").
				AvailableUpgrades("4.18.12")).
			Region(cmv1.NewCloudRegion().ID("us-east-1")).
			Hypershift(cmv1.NewHypershift().Enabled(true)).
			CreationTimestamp(time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)),
	)

	gate := mustBuildGate("gate-418", "API removals in 4.18", false,
		time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC))

	mock := &mockOCMClient{
		gates:          []*cmv1.VersionGate{gate},
		gateAgreements: []*cmv1.VersionGateAgreement{mustBuildGateAgreement("gate-418")},
	}

	result, err := CheckAll(mock, cluster, "4.18.12", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertNoBlockers(t, result)
}

// =============================================================================
// CROSS-CUTTING: "At latest" vs "blocked by gates"
// =============================================================================

// Cluster on latest version — should be ELIGIBLE with AT_LATEST_VERSION.
func TestAtLatestVersion(t *testing.T) {
	cluster := readyHCPCluster("4.22.20", "stable")

	mock := &mockOCMClient{}

	result, err := CheckAll(mock, cluster, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertNoBlockers(t, result)
	assertFinding(t, result, ReasonAtLatestVersion, SeverityOK)
}

// =============================================================================
// CROSS-CUTTING: Multiple blockers in one pass
// =============================================================================

// Cluster with Limited Support AND unacked gates — should report BOTH.
func TestMultipleBlockers(t *testing.T) {
	cluster := readyClassicCluster("4.17.33", "stable", "4.18.12")

	gate := mustBuildGate("gate-418", "API removals in 4.18", false,
		time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC))

	mock := &mockOCMClient{
		limitedSupportReasons: []*cmv1.LimitedSupportReason{
			mustBuildLS("Network egress blocked"),
		},
		gates:          []*cmv1.VersionGate{gate},
		gateAgreements: []*cmv1.VersionGateAgreement{},
	}

	result, err := CheckAll(mock, cluster, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.Eligible {
		t.Error("expected NOT eligible")
	}
	assertFinding(t, result, ReasonLimitedSupport, SeverityBlocker)
	assertFinding(t, result, ReasonGateUnacked, SeverityBlocker)

	if result.BlockerCount() < 2 {
		t.Errorf("expected at least 2 blockers, got %d", result.BlockerCount())
	}
}

// Cluster NOT ready — should block immediately.
func TestClusterNotReady(t *testing.T) {
	cluster := mustBuildCluster(
		cmv1.NewCluster().
			ID("error-cluster").
			Name("error-cluster").
			State(cmv1.ClusterStateError).
			OpenshiftVersion("4.17.33").
			Version(cmv1.NewVersion().ID("openshift-v4.17.33").ChannelGroup("stable").
				AvailableUpgrades("4.17.34")).
			Region(cmv1.NewCloudRegion().ID("us-east-1")).
			Hypershift(cmv1.NewHypershift().Enabled(true)).
			CreationTimestamp(time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)),
	)

	mock := &mockOCMClient{}

	result, err := CheckAll(mock, cluster, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertFinding(t, result, ReasonClusterNotReady, SeverityBlocker)
}

// =============================================================================
// COVERAGE SUMMARY (validated by tests above)
// =============================================================================
//
// Day 1 POC catches (6/19):
//   OHSS-52583 — GATE_UNACKED           ✓ tested
//   OHSS-58695 — GATE_UNACKED           ✓ tested
//   OHSS-52268 — UPGRADE_IN_FLIGHT      ✓ tested (partial)
//   OHSS-55966 — UPGRADE_IN_FLIGHT      ✓ tested (partial)
//   OHSS-57359 — LIMITED_SUPPORT         ✓ tested
//   OHSS-52604 — not detectable (Day 2) ✓ tested (confirms gap)
//
// Day 2 gaps (8 tickets — require in-cluster checks):
//   OHSS-58345 — RBAC drift             ✓ tested (confirms gap)
//   OHSS-58084 — boot image skew        ✓ tested (confirms gap)
//   OHSS-58032 — WifConfig 404          ✓ tested (confirms gap)
//   OHSS-53365 — pull secret            ✓ tested (confirms gap)
//   OHSS-53041 — incompatible operator  ✓ tested (confirms gap)
//   OHSS-55964 — console plugins        ✓ tested (confirms gap)
//   OHSS-54695 — critical alerts        ✓ tested (confirms gap)
//   OHSS-54944 — degraded node          ✓ tested (confirms gap)
//
// Day 3 gaps (5 tickets — require cloud API or CLI validation):
//   OHSS-56299 — invalid autoscaler     ✓ tested (confirms gap)
//   OHSS-52380 — no egress              ✓ tested (confirms gap)
//   OHSS-54291 — IMDSv2 SCP             ✓ tested (confirms gap)
//   OHSS-57568 — cloud config           ✓ tested (confirms gap)
//   OHSS-52328 — GPU quota              ✓ tested (confirms gap)

func TestGateFiltering_STSOnlySkippedForNonSTS(t *testing.T) {
	cluster := mustBuildCluster(
		cmv1.NewCluster().
			ID("test-cluster-id").
			Name("test-cluster").
			State(cmv1.ClusterStateReady).
			OpenshiftVersion("4.20.44").
			Version(cmv1.NewVersion().ID("openshift-v4.20.44").ChannelGroup("stable").
				AvailableUpgrades("4.21.40")).
			Region(cmv1.NewCloudRegion().ID("us-east-1")).
			Hypershift(cmv1.NewHypershift().Enabled(false)).
			CreationTimestamp(time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)),
	)

	stsGate := mustBuildGate("gate-sts", "STS permissions for 4.21", true,
		time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))

	mock := &mockOCMClient{
		gates:          []*cmv1.VersionGate{stsGate},
		gateAgreements: []*cmv1.VersionGateAgreement{},
	}

	result, err := CheckAll(mock, cluster, "4.21.40", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !result.Eligible {
		t.Error("expected ELIGIBLE — STS-only gate should be skipped for non-STS cluster")
	}
	if len(result.Gates) != 0 {
		t.Errorf("expected 0 gates in result, got %d", len(result.Gates))
	}
}

func TestGateFiltering_WIFGateSkippedForNonGCP(t *testing.T) {
	cluster := mustBuildCluster(
		cmv1.NewCluster().
			ID("test-cluster-id").
			Name("test-cluster").
			State(cmv1.ClusterStateReady).
			OpenshiftVersion("4.20.44").
			Version(cmv1.NewVersion().ID("openshift-v4.20.44").ChannelGroup("stable").
				AvailableUpgrades("4.21.40")).
			Region(cmv1.NewCloudRegion().ID("us-east-1")).
			CloudProvider(cmv1.NewCloudProvider().ID("aws")).
			Hypershift(cmv1.NewHypershift().Enabled(false)).
			CreationTimestamp(time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)),
	)

	wifGate := mustBuildGateWithLabel("gate-wif", "WIF config update required", "api.openshift.com/gate-wif", false,
		time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))

	mock := &mockOCMClient{
		gates:          []*cmv1.VersionGate{wifGate},
		gateAgreements: []*cmv1.VersionGateAgreement{},
	}

	result, err := CheckAll(mock, cluster, "4.21.40", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !result.Eligible {
		t.Error("expected ELIGIBLE — WIF gate should be skipped for non-GCP cluster")
	}
}

func TestGateFiltering_STSGateShownForSTSCluster(t *testing.T) {
	cluster := mustBuildCluster(
		cmv1.NewCluster().
			ID("test-cluster-id").
			Name("test-cluster").
			State(cmv1.ClusterStateReady).
			OpenshiftVersion("4.20.44").
			Version(cmv1.NewVersion().ID("openshift-v4.20.44").ChannelGroup("stable").
				AvailableUpgrades("4.21.40")).
			Region(cmv1.NewCloudRegion().ID("us-east-1")).
			AWS(cmv1.NewAWS().STS(cmv1.NewSTS().RoleARN("arn:aws:iam::role/test"))).
			Hypershift(cmv1.NewHypershift().Enabled(false)).
			CreationTimestamp(time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)),
	)

	stsGate := mustBuildGate("gate-sts", "STS permissions for 4.21", true,
		time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))

	mock := &mockOCMClient{
		gates:          []*cmv1.VersionGate{stsGate},
		gateAgreements: []*cmv1.VersionGateAgreement{},
	}

	result, err := CheckAll(mock, cluster, "4.21.40", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.Eligible {
		t.Error("expected NOT eligible — STS gate should block STS cluster")
	}
	assertFinding(t, result, ReasonGateUnacked, SeverityBlocker)
}

// Z-stream upgrade should skip gate evaluation entirely.
func TestGateFiltering_ZStreamSkipsGates(t *testing.T) {
	cluster := mustBuildCluster(
		cmv1.NewCluster().
			ID("test-cluster-id").
			Name("test-cluster").
			State(cmv1.ClusterStateReady).
			OpenshiftVersion("4.17.33").
			Version(cmv1.NewVersion().ID("openshift-v4.17.33").ChannelGroup("stable").
				AvailableUpgrades("4.17.34")).
			Region(cmv1.NewCloudRegion().ID("us-east-1")).
			Hypershift(cmv1.NewHypershift().Enabled(true)).
			CreationTimestamp(time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)),
	)

	gate := mustBuildGate("gate-417-zstream", "Should not appear for z-stream", false,
		time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC))

	mock := &mockOCMClient{
		gates:          []*cmv1.VersionGate{gate},
		gateAgreements: []*cmv1.VersionGateAgreement{},
	}

	result, err := CheckAll(mock, cluster, "4.17.34", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertNoBlockers(t, result)
	if len(result.Gates) != 0 {
		t.Errorf("expected no gates for z-stream upgrade, got %d", len(result.Gates))
	}
}

// Minor-only target (X.Y) must not match a prerelease when that is the only available version.
func TestTargetVersion_MinorOnly_ExcludesPrerelease(t *testing.T) {
	cluster := readyHCPCluster("4.18.20", "stable", "4.19.0-rc.2")

	mock := &mockOCMClient{
		gates:          []*cmv1.VersionGate{},
		gateAgreements: []*cmv1.VersionGateAgreement{},
	}

	result, err := CheckAll(mock, cluster, "4.19", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.Eligible {
		t.Error("expected NOT eligible — minor-only target should not match a prerelease")
	}
	assertFinding(t, result, ReasonTargetNotAvailable, SeverityBlocker)
}

// Cross-channel: cluster on stable shows available upgrades in fast channel.
func TestCrossChannel_FastShowsUpgrades(t *testing.T) {
	cluster := readyHCPCluster("4.22.25", "stable") // no upgrades in stable

	mock := &mockOCMClient{
		crossChannelUpgrades: []string{"4.22.26", "4.22.27"},
	}

	result, err := CheckAll(mock, cluster, "", "fast")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !result.Eligible {
		t.Error("expected eligible — upgrades exist in fast channel")
	}
	if result.RequestedChannelGroup != "fast" {
		t.Errorf("expected RequestedChannelGroup=fast, got %q", result.RequestedChannelGroup)
	}
	if len(result.AvailableUpgrades) != 2 {
		t.Errorf("expected 2 available upgrades, got %d", len(result.AvailableUpgrades))
	}
}

// Cross-channel: cluster on stable with no upgrades in fast channel — not a blocker when no target specified.
func TestCrossChannel_FastNoUpgrades(t *testing.T) {
	cluster := readyHCPCluster("4.22.25", "stable")

	mock := &mockOCMClient{
		crossChannelUpgrades: []string{},
	}

	result, err := CheckAll(mock, cluster, "", "fast")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !result.Eligible {
		t.Error("expected eligible — no upgrades in fast channel is not a blocker when no target specified")
	}
	assertFinding(t, result, ReasonAtLatestVersion, SeverityOK)
}

// Cross-channel: specific target version available in fast channel.
func TestCrossChannel_TargetAvailableInFast(t *testing.T) {
	cluster := readyHCPCluster("4.22.25", "stable")

	mock := &mockOCMClient{
		crossChannelUpgrades: []string{"4.22.26", "4.22.27"},
		gates:                []*cmv1.VersionGate{},
		gateAgreements:       []*cmv1.VersionGateAgreement{},
	}

	result, err := CheckAll(mock, cluster, "4.22.26", "fast")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertNoBlockers(t, result)
	if result.RequestedChannelGroup != "fast" {
		t.Errorf("expected RequestedChannelGroup=fast, got %q", result.RequestedChannelGroup)
	}
}

// Same channel group as cluster — RequestedChannelGroup should be empty (no cross-channel).
func TestSameChannel_NoRequestedChannelGroup(t *testing.T) {
	cluster := readyHCPCluster("4.22.25", "stable", "4.22.26")

	mock := &mockOCMClient{
		gates:          []*cmv1.VersionGate{},
		gateAgreements: []*cmv1.VersionGateAgreement{},
	}

	result, err := CheckAll(mock, cluster, "", "stable")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.RequestedChannelGroup != "" {
		t.Errorf("expected empty RequestedChannelGroup for same channel, got %q", result.RequestedChannelGroup)
	}
}

// =============================================================================
// Cross-major upgrade (4.x → 5.0)

// Cross-major target not in available upgrades (same channel) — expect TARGET_NOT_AVAILABLE + CROSS_MAJOR_UPGRADE.
func TestCrossMajor_TargetNotAvailableInSameChannel(t *testing.T) {
	// 5.0.x not in available upgrades for a 4.22 cluster on stable
	cluster := readyHCPCluster("4.22.25", "stable", "4.22.26", "4.22.27")

	mock := &mockOCMClient{
		gates:          []*cmv1.VersionGate{},
		gateAgreements: []*cmv1.VersionGateAgreement{},
	}

	result, err := CheckAll(mock, cluster, "5.0.1", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.Eligible {
		t.Error("expected ineligible — 5.0.1 is not in available targets")
	}
	assertFinding(t, result, ReasonTargetNotAvailable, SeverityBlocker)
	assertFinding(t, result, ReasonCrossMajorUpgrade, SeverityWarning)
}

// Cross-major target not available in cross-channel query — expect TARGET_NOT_AVAILABLE + CROSS_MAJOR_UPGRADE.
func TestCrossMajor_TargetNotAvailableInCandidateChannel(t *testing.T) {
	cluster := readyHCPCluster("4.22.25", "stable")

	mock := &mockOCMClient{
		// crossChannelUpgrades returns nothing — 5.0.x not yet HCP-enabled in this env
		crossChannelUpgrades: []string{},
	}

	result, err := CheckAll(mock, cluster, "5.0.1", "candidate")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.Eligible {
		t.Error("expected ineligible — 5.0.1 not in candidate channel available targets")
	}
	assertFinding(t, result, ReasonTargetNotAvailable, SeverityBlocker)
	assertFinding(t, result, ReasonCrossMajorUpgrade, SeverityWarning)
}

// Cross-major target available in cross-channel query — no cross-major warning, only gate checks.
func TestCrossMajor_TargetAvailableInCandidateChannel(t *testing.T) {
	cluster := readyHCPCluster("4.22.25", "stable")

	mock := &mockOCMClient{
		crossChannelUpgrades: []string{"5.0.1", "5.0.2"},
		gates:                []*cmv1.VersionGate{},
		gateAgreements:       []*cmv1.VersionGateAgreement{},
	}

	result, err := CheckAll(mock, cluster, "5.0.1", "candidate")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertNoBlockers(t, result)
	for _, f := range result.Findings {
		if f.ReasonCode == ReasonCrossMajorUpgrade {
			t.Error("expected no CROSS_MAJOR_UPGRADE finding when target is available")
		}
	}
}

// isCrossMajor unit tests.
func TestIsCrossMajor(t *testing.T) {
	cases := []struct {
		cluster string
		target  string
		want    bool
	}{
		{"4.22.25", "5.0.1", true},
		{"4.22.25", "5.0", true},
		{"4.22.25", "4.23.0", false},
		{"4.22.25", "4.22.26", false},
		{"5.0.1", "5.0.2", false},
		{"", "5.0.1", false},
		{"4.22.25", "", false},
	}
	for _, c := range cases {
		got := isCrossMajor(c.cluster, c.target)
		if got != c.want {
			t.Errorf("isCrossMajor(%q, %q) = %v, want %v", c.cluster, c.target, got, c.want)
		}
	}
}

// 5.0 version gates are queried and surfaced when target is cross-major and explicitly pinned.
func TestCrossMajor_GatesFor5xQueried(t *testing.T) {
	cluster := readyHCPCluster("4.22.25", "stable")
	gate := mustBuildGate("gate-5-0-ack", "Acknowledge 5.0 upgrade requirements", false,
		time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC))

	mock := &mockOCMClient{
		crossChannelUpgrades: []string{"5.0.1"},
		gates:                []*cmv1.VersionGate{gate},
		gateAgreements:       []*cmv1.VersionGateAgreement{},
	}

	result, err := CheckAll(mock, cluster, "5.0.1", "candidate")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.Eligible {
		t.Error("expected ineligible — 5.0 gate not acknowledged")
	}
	assertFinding(t, result, ReasonGateUnacked, SeverityBlocker)
}
