// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

// Package clusterautoscaler holds the Cobra/pflag-aware CLI logic for the Hosted Control Plane (HCP)
// Phase-2 cluster autoscaler surface (ROSA-88): flag registration for the fields that exist only on
// HCP, and construction of the sparse request `rosa edit autoscaler` sends for HCP clusters.
//
// This cannot live in pkg/clusterautoscaler: it reads *pflag.FlagSet.Changed() to decide which fields
// the user actually typed, and pkg/ must never import Cobra or pflag for new code (see
// guidelines/ARCHITECTURE.md's Boundary Rules). pkg/ocm/clusterautoscaler.go stays the pure, Cobra-free
// layer that turns a finished *cmv1.ClusterAutoscaler into an API call.
package clusterautoscaler

import (
	"strconv"

	cmv1 "github.com/openshift-online/ocm-sdk-go/clustersmgmt/v1"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/openshift/rosa/pkg/clusterautoscaler"
)

const (
	expandersFlag              = "expanders"
	maxFreeDifferenceRatioFlag = "max-free-difference-ratio"
	kubeClientQPSFlag          = "kube-client-qps"
	kubeClientBurstFlag        = "kube-client-burst"

	hostedCpOnlyHelpMsg = "Only supported for Hosted Control Plane (HCP) clusters."
)

// The flag names below are the ones BuildHostedCpAutoscalerRequest and ValidateHostedCpPhase1FieldFormats
// read Changed() for. They are plain flag names (not Cobra/pflag types), part of the shipped CLI
// contract, and intentionally duplicated here from pkg/clusterautoscaler rather than imported, since
// that package's flag-name constants are unexported; clusterautoscaler_test.go asserts they stay in
// sync with pkg/clusterautoscaler.HostedCpPhase1FlagNames() / HostedCpPhase2ScaleDownFlagNames().
const (
	maxNodesTotalFlag          = "max-nodes-total"
	maxPodGracePeriodFlag      = "max-pod-grace-period"
	podPriorityThresholdFlag   = "pod-priority-threshold"
	maxNodeProvisionTimeFlag   = "max-node-provision-time"
	balancingIgnoredLabelsFlag = "balancing-ignored-labels"

	scaleDownEnabledFlag              = "scale-down-enabled"
	scaleDownUnneededTimeFlag         = "scale-down-unneeded-time"
	scaleDownUtilizationThresholdFlag = "scale-down-utilization-threshold"
	scaleDownDelayAfterAddFlag        = "scale-down-delay-after-add"
	scaleDownDelayAfterDeleteFlag     = "scale-down-delay-after-delete"
	scaleDownDelayAfterFailureFlag    = "scale-down-delay-after-failure"
)

// HostedCpAutoscalerArgs holds the Phase-2 fields with no Classic OCM equivalent: they exist only on
// HCP, so they are registered separately from clusterautoscaler.AddClusterAutoscalerFlags.
type HostedCpAutoscalerArgs struct {
	Expanders              []string
	MaxFreeDifferenceRatio string
	KubeClientQPS          int
	KubeClientBurst        int
}

// AddHostedCpAutoscalerFlags registers the Phase-2 flags that exist only for Hosted Control Plane
// clusters. Call this only from `rosa edit autoscaler`: `rosa create cluster` and `rosa create
// autoscaler` do not support HCP, and Classic clusters have no equivalent for these fields, so they
// must not be added to clusterautoscaler.AddClusterAutoscalerFlags.
func AddHostedCpAutoscalerFlags(cmd *cobra.Command) *HostedCpAutoscalerArgs {
	args := &HostedCpAutoscalerArgs{}

	cmd.Flags().StringSliceVar(
		&args.Expanders,
		expandersFlag,
		nil,
		"The order in which the autoscaler chooses an expander when scaling up a node pool. Allowed "+
			"values are 'Priority', 'LeastWaste' and 'Random': 1 to 3 entries, no duplicates. Order is "+
			"significant, the autoscaler tries the first expander first. "+hostedCpOnlyHelpMsg,
	)

	cmd.Flags().StringVar(
		&args.MaxFreeDifferenceRatio,
		maxFreeDifferenceRatioFlag,
		"",
		"How different the free resources of two node pools can be before the autoscaler stops "+
			"treating them as similar, as a ratio between 0 and 1. For example, 0.1 means 10%. "+
			hostedCpOnlyHelpMsg,
	)

	cmd.Flags().IntVar(
		&args.KubeClientQPS,
		kubeClientQPSFlag,
		0,
		"The queries-per-second rate limit the autoscaler's Kubernetes API client uses against "+
			"kube-apiserver, from -1 to 1000. -1 disables client-side rate limiting; 0 uses client-go's "+
			"default of 5. Omit this flag to use the platform default. "+hostedCpOnlyHelpMsg,
	)

	cmd.Flags().IntVar(
		&args.KubeClientBurst,
		kubeClientBurstFlag,
		0,
		"The burst capacity for the autoscaler's Kubernetes API client, from 1 to 2000, used together "+
			"with --"+kubeClientQPSFlag+" to absorb short request spikes. Omit this flag to use the "+
			"platform default. "+hostedCpOnlyHelpMsg,
	)

	return args
}

// SupportedHostedCpFlagNames returns every flag name `rosa edit autoscaler` accepts for a Hosted
// Control Plane cluster: the 4 Phase-1 flags, the 7 Classic flags Phase-2 unblocks for HCP, and the 4
// flags that exist only on HCP. Validation error messages are built from this single list, so adding a
// flag here is the only change needed to keep them in sync.
func SupportedHostedCpFlagNames() []string {
	names := append([]string{}, clusterautoscaler.HostedCpPhase1FlagNames()...)
	names = append(names, clusterautoscaler.HostedCpPhase2ScaleDownFlagNames()...)
	return append(names, hostedCpOnlyFlagNames()...)
}

// hostedCpOnlyFlagNames returns the flag names that exist only for Hosted Control Plane clusters: no
// Classic OCM equivalent exists, so they must be rejected on Classic. SupportedHostedCpFlagNames and
// ValidateHostedCpOnlyFlagsForClassic both build from this single list so they can't drift apart.
func hostedCpOnlyFlagNames() []string {
	return []string{expandersFlag, maxFreeDifferenceRatioFlag, kubeClientQPSFlag, kubeClientBurstFlag}
}

// UpdateFlagHelpForHostedCpSupport rewrites the help text of the 7 scale-down/balancing-labels flags
// AddClusterAutoscalerFlags registers as Classic-only, since `rosa edit autoscaler` also accepts them
// for Hosted Control Plane clusters. AddClusterAutoscalerFlags is shared with `rosa create autoscaler`
// and `rosa create cluster`, neither of which gained HCP support for these fields (both still reject
// any Hypershift-enabled cluster outright), so their help text must keep the Classic-only caveat.
// Call this only from cmd/edit/autoscaler, after AddClusterAutoscalerFlags has registered the flags.
func UpdateFlagHelpForHostedCpSupport(cmd *cobra.Command) {
	usage := map[string]string{
		"balancing-ignored-labels": "A comma-separated list of label keys that cluster autoscaler " +
			"should ignore when considering node group similarity. Pass an empty string " +
			"(--balancing-ignored-labels \"\") to remove all previously configured labels.",
		"scale-down-enabled": "Should cluster-autoscaler be able to scale down the cluster.",
		"scale-down-unneeded-time": "Increasing value will make nodes stay up longer, waiting for pods " +
			"to be scheduled while decreasing value will make nodes be deleted sooner.",
		"scale-down-utilization-threshold": "Node utilization level, defined as sum of requested " +
			"resources divided by capacity, below which a node can be considered for scale down. Value " +
			"must be greater than 0 and less than 1.",
		"scale-down-delay-after-add": "After a scale-up, consider scaling down only after this amount " +
			"of time.",
		"scale-down-delay-after-delete": "After a scale-down, consider scaling down again only after " +
			"this amount of time.",
		"scale-down-delay-after-failure": "After a failing scale-down, consider scaling down again only " +
			"after this amount of time.",
	}

	for name, text := range usage {
		if f := cmd.Flags().Lookup(name); f != nil {
			f.Usage = text
		}
	}
}

// BuildHostedCpAutoscalerRequest builds the sparse autoscaler request for a Hosted Control Plane
// cluster: it contains only the fields the user actually typed on the command line. Clusters Service
// keeps the current value of every field the request omits, so, unlike Classic, this must never copy
// the cluster's existing configuration into the request first. It also never suppresses a field the
// user typed to avoid a Clusters Service conflict (for example disabling scale-down while also typing
// a scale-down subfield): Clusters Service is authoritative and returns its own clear error for that.
//
// This includes the four pre-existing Phase-1 fields (max-nodes-total, max-pod-grace-period,
// max-node-provision-time, pod-priority-threshold), even though the CLI sent those densely, merging in
// the cluster's current values for anything unchanged, before this change. That merge-then-send-dense
// behavior is deliberately not preserved here: Clusters Service's mapper already only ever assigns
// fields it receives and never clears what it doesn't (true for every Phase-1 field, since none of
// them interact with each other), so omitting an unchanged Phase-1 field is equivalent to re-sending
// its current value, without the extra GET-then-merge round trip and its staleness window. The other
// 11 fields (the scale-down block, balancing-ignored-labels, expanders, max-free-difference-ratio,
// kube-client-qps, kube-client-burst) have no prior dense behavior to preserve at all: the CLI
// previously rejected every one of them for HCP before a request was ever built.
//
// args must come directly from the *clusterautoscaler.AutoscalerArgs that
// clusterautoscaler.AddClusterAutoscalerFlags returned for this command: Cobra binds flag values into
// it as it parses, so the fields this function reads are already populated by the time this runs,
// without needing clusterautoscaler.GetAutoscalerOptions or PrefillAutoscalerArgs.
func BuildHostedCpAutoscalerRequest(
	flags *pflag.FlagSet, args *clusterautoscaler.AutoscalerArgs, hcpArgs *HostedCpAutoscalerArgs,
) *cmv1.ClusterAutoscalerBuilder {
	builder := cmv1.NewClusterAutoscaler()

	if flags.Changed(maxNodesTotalFlag) {
		builder.ResourceLimits(cmv1.NewAutoscalerResourceLimits().MaxNodesTotal(args.ResourceLimits.MaxNodesTotal))
	}
	if flags.Changed(maxPodGracePeriodFlag) {
		builder.MaxPodGracePeriod(args.MaxPodGracePeriod)
	}
	if flags.Changed(podPriorityThresholdFlag) {
		builder.PodPriorityThreshold(args.PodPriorityThreshold)
	}
	if flags.Changed(maxNodeProvisionTimeFlag) {
		builder.MaxNodeProvisionTime(args.MaxNodeProvisionTime)
	}
	if flags.Changed(balancingIgnoredLabelsFlag) {
		builder.BalancingIgnoredLabels(args.BalancingIgnoredLabels...)
	}

	if scaleDown := buildScaleDown(flags, args); scaleDown != nil {
		builder.ScaleDown(scaleDown)
	}

	if flags.Changed(expandersFlag) {
		builder.Expanders(hcpArgs.Expanders...)
	}
	if flags.Changed(maxFreeDifferenceRatioFlag) {
		builder.MaxFreeDifferenceRatio(hcpArgs.MaxFreeDifferenceRatio)
	}
	if flags.Changed(kubeClientQPSFlag) {
		builder.KubeClientQPS(hcpArgs.KubeClientQPS)
	}
	if flags.Changed(kubeClientBurstFlag) {
		builder.KubeClientBurst(hcpArgs.KubeClientBurst)
	}

	return builder
}

// scaleDownFlagNames lists every --scale-down-* flag. buildScaleDown checks this list, rather than a
// hand-tracked bool paired with each field copy below, so a future field addition can't compile with
// the field copied but its presence forgotten: there is nothing left to forget.
var scaleDownFlagNames = []string{
	scaleDownEnabledFlag, scaleDownUnneededTimeFlag, scaleDownUtilizationThresholdFlag,
	scaleDownDelayAfterAddFlag, scaleDownDelayAfterDeleteFlag, scaleDownDelayAfterFailureFlag,
}

// buildScaleDown returns nil when the user typed no --scale-down-* flag, so the caller never adds an
// empty scale_down block to the request.
func buildScaleDown(
	flags *pflag.FlagSet, args *clusterautoscaler.AutoscalerArgs,
) *cmv1.AutoscalerScaleDownConfigBuilder {
	anyChanged := false
	for _, flag := range scaleDownFlagNames {
		if flags.Changed(flag) {
			anyChanged = true
			break
		}
	}
	if !anyChanged {
		return nil
	}

	scaleDown := cmv1.NewAutoscalerScaleDownConfig()
	if flags.Changed(scaleDownEnabledFlag) {
		scaleDown.Enabled(args.ScaleDown.Enabled)
	}
	if flags.Changed(scaleDownUnneededTimeFlag) {
		scaleDown.UnneededTime(args.ScaleDown.UnneededTime)
	}
	if flags.Changed(scaleDownUtilizationThresholdFlag) {
		// strconv.FormatFloat with -1 precision emits the shortest decimal string that round-trips to
		// this exact value (0.5 stays "0.5"), unlike fmt.Sprintf("%f", ...) which pads to "0.500000"
		// and unlike "%.2f" which would silently round a value like 0.555 instead of letting Clusters
		// Service reject it for exceeding 2 decimal places.
		scaleDown.UtilizationThreshold(strconv.FormatFloat(args.ScaleDown.UtilizationThreshold, 'f', -1, 64))
	}
	if flags.Changed(scaleDownDelayAfterAddFlag) {
		scaleDown.DelayAfterAdd(args.ScaleDown.DelayAfterAdd)
	}
	if flags.Changed(scaleDownDelayAfterDeleteFlag) {
		scaleDown.DelayAfterDelete(args.ScaleDown.DelayAfterDelete)
	}
	if flags.Changed(scaleDownDelayAfterFailureFlag) {
		scaleDown.DelayAfterFailure(args.ScaleDown.DelayAfterFailure)
	}
	return scaleDown
}
