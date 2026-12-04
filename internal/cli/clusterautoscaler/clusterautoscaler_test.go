// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package clusterautoscaler

import (
	"bytes"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	cmv1 "github.com/openshift-online/ocm-sdk-go/clustersmgmt/v1"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/openshift/rosa/pkg/clusterautoscaler"
)

func newHostedCpEditCommand() (*cobra.Command, *clusterautoscaler.AutoscalerArgs, *HostedCpAutoscalerArgs) {
	cmd := &cobra.Command{}
	args := clusterautoscaler.AddClusterAutoscalerFlags(cmd, "")
	hcpArgs := AddHostedCpAutoscalerFlags(cmd)
	return cmd, args, hcpArgs
}

func marshal(builder *cmv1.ClusterAutoscalerBuilder) string {
	object, err := builder.Build()
	Expect(err).NotTo(HaveOccurred())
	var buf bytes.Buffer
	Expect(cmv1.MarshalClusterAutoscaler(object, &buf)).To(Succeed())
	return buf.String()
}

var _ = Describe("BuildHostedCpAutoscalerRequest", func() {
	It("sends only the field the user typed", func() {
		cmd, args, hcpArgs := newHostedCpEditCommand()
		Expect(cmd.Flags().Set("max-nodes-total", "100")).To(Succeed())

		out := marshal(BuildHostedCpAutoscalerRequest(cmd.Flags(), args, hcpArgs))

		Expect(out).To(MatchJSON(`{"kind":"ClusterAutoscaler","resource_limits":{"max_nodes_total":100}}`))
	})

	It(`sends exactly {"scale_down":{"enabled":false}} when only --scale-down-enabled=false is set`, func() {
		cmd, args, hcpArgs := newHostedCpEditCommand()
		Expect(cmd.Flags().Set("scale-down-enabled", "false")).To(Succeed())

		out := marshal(BuildHostedCpAutoscalerRequest(cmd.Flags(), args, hcpArgs))

		Expect(out).To(MatchJSON(`{"kind":"ClusterAutoscaler","scale_down":{"enabled":false}}`))
	})

	It("formats the utilization threshold without padding", func() {
		cmd, args, hcpArgs := newHostedCpEditCommand()
		Expect(cmd.Flags().Set("scale-down-utilization-threshold", "0.5")).To(Succeed())

		out := marshal(BuildHostedCpAutoscalerRequest(cmd.Flags(), args, hcpArgs))

		Expect(out).To(MatchJSON(`{"kind":"ClusterAutoscaler","scale_down":{"utilization_threshold":"0.5"}}`))
	})

	It("does not round a 3-decimal utilization threshold, leaving it for Clusters Service to reject", func() {
		cmd, args, hcpArgs := newHostedCpEditCommand()
		Expect(cmd.Flags().Set("scale-down-utilization-threshold", "0.555")).To(Succeed())

		out := marshal(BuildHostedCpAutoscalerRequest(cmd.Flags(), args, hcpArgs))

		Expect(out).To(MatchJSON(`{"kind":"ClusterAutoscaler","scale_down":{"utilization_threshold":"0.555"}}`))
	})

	It("sends an empty list when --balancing-ignored-labels is cleared", func() {
		cmd, args, hcpArgs := newHostedCpEditCommand()
		Expect(cmd.Flags().Set("balancing-ignored-labels", "")).To(Succeed())

		out := marshal(BuildHostedCpAutoscalerRequest(cmd.Flags(), args, hcpArgs))

		Expect(out).To(MatchJSON(`{"kind":"ClusterAutoscaler","balancing_ignored_labels":[]}`))
	})

	It("omits balancing_ignored_labels entirely when the flag is not set", func() {
		cmd, args, hcpArgs := newHostedCpEditCommand()
		Expect(cmd.Flags().Set("max-nodes-total", "100")).To(Succeed())

		out := marshal(BuildHostedCpAutoscalerRequest(cmd.Flags(), args, hcpArgs))

		Expect(out).NotTo(ContainSubstring("balancing_ignored_labels"))
	})

	It("preserves expander order", func() {
		cmd, args, hcpArgs := newHostedCpEditCommand()
		Expect(cmd.Flags().Set("expanders", "Priority,LeastWaste")).To(Succeed())

		out := marshal(BuildHostedCpAutoscalerRequest(cmd.Flags(), args, hcpArgs))

		Expect(out).To(MatchJSON(`{"kind":"ClusterAutoscaler","expanders":["Priority","LeastWaste"]}`))
	})

	It("sends an empty list when --expanders is cleared", func() {
		cmd, args, hcpArgs := newHostedCpEditCommand()
		Expect(cmd.Flags().Set("expanders", "")).To(Succeed())

		out := marshal(BuildHostedCpAutoscalerRequest(cmd.Flags(), args, hcpArgs))

		Expect(out).To(MatchJSON(`{"kind":"ClusterAutoscaler","expanders":[]}`))
	})

	It("omits expanders entirely when the flag is not set", func() {
		cmd, args, hcpArgs := newHostedCpEditCommand()
		Expect(cmd.Flags().Set("max-nodes-total", "100")).To(Succeed())

		out := marshal(BuildHostedCpAutoscalerRequest(cmd.Flags(), args, hcpArgs))

		Expect(out).NotTo(ContainSubstring("expanders"))
	})

	It("sends kube_client_qps when explicitly set to 0, not omitted as a zero value", func() {
		cmd, args, hcpArgs := newHostedCpEditCommand()
		Expect(cmd.Flags().Set("kube-client-qps", "0")).To(Succeed())

		out := marshal(BuildHostedCpAutoscalerRequest(cmd.Flags(), args, hcpArgs))

		Expect(out).To(MatchJSON(`{"kind":"ClusterAutoscaler","kube_client_qps":0}`))
	})

	It("sends kube_client_qps when explicitly set to -1", func() {
		cmd, args, hcpArgs := newHostedCpEditCommand()
		Expect(cmd.Flags().Set("kube-client-qps", "-1")).To(Succeed())

		out := marshal(BuildHostedCpAutoscalerRequest(cmd.Flags(), args, hcpArgs))

		Expect(out).To(MatchJSON(`{"kind":"ClusterAutoscaler","kube_client_qps":-1}`))
	})

	It("sends neither expanders nor max_free_difference_ratio when neither flag is set", func() {
		cmd, args, hcpArgs := newHostedCpEditCommand()
		Expect(cmd.Flags().Set("max-nodes-total", "100")).To(Succeed())

		out := marshal(BuildHostedCpAutoscalerRequest(cmd.Flags(), args, hcpArgs))

		Expect(out).NotTo(ContainSubstring("expanders"))
		Expect(out).NotTo(ContainSubstring("max_free_difference_ratio"))
	})
})

var _ = Describe("ValidateHostedCpAutoscalerFlags", func() {
	It("rejects a Classic-only flag", func() {
		cmd, _, _ := newHostedCpEditCommand()
		Expect(cmd.Flags().Set("log-verbosity", "3")).To(Succeed())

		err := ValidateHostedCpAutoscalerFlags(cmd)

		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("log-verbosity"))
	})

	It("requires at least one supported flag", func() {
		cmd, _, _ := newHostedCpEditCommand()

		err := ValidateHostedCpAutoscalerFlags(cmd)

		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("Must supply at least one"))
	})

	It("accepts a ported Phase-2 flag alone", func() {
		cmd, _, _ := newHostedCpEditCommand()
		Expect(cmd.Flags().Set("scale-down-enabled", "false")).To(Succeed())

		Expect(ValidateHostedCpAutoscalerFlags(cmd)).To(Succeed())
	})

	It("accepts a new HCP-only flag alone", func() {
		cmd, _, _ := newHostedCpEditCommand()
		Expect(cmd.Flags().Set("kube-client-burst", "300")).To(Succeed())

		Expect(ValidateHostedCpAutoscalerFlags(cmd)).To(Succeed())
	})
})

var _ = Describe("ValidateHostedCpOnlyFlagsForClassic", func() {
	It("rejects --expanders on a Classic cluster", func() {
		cmd, _, _ := newHostedCpEditCommand()
		Expect(cmd.Flags().Set("expanders", "Priority")).To(Succeed())

		err := ValidateHostedCpOnlyFlagsForClassic(cmd)

		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("expanders"))
	})

	It("accepts Phase-1 flags on a Classic cluster", func() {
		cmd, _, _ := newHostedCpEditCommand()
		Expect(cmd.Flags().Set("max-nodes-total", "100")).To(Succeed())

		Expect(ValidateHostedCpOnlyFlagsForClassic(cmd)).To(Succeed())
	})
})

// These specs guard the client-side format checks HCP edits lost when the edit path stopped routing
// through clusterautoscaler.GetAutoscalerOptions. pod-priority-threshold is deliberately absent here:
// GetAutoscalerOptions never validated it beyond Cobra's own int parsing either.
var _ = Describe("ValidateHostedCpPhase1FieldFormats", func() {
	It("rejects a malformed max-node-provision-time duration", func() {
		cmd, args, _ := newHostedCpEditCommand()
		Expect(cmd.Flags().Set("max-node-provision-time", "16")).To(Succeed())

		err := ValidateHostedCpPhase1FieldFormats(cmd.Flags(), args)

		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("missing unit in duration"))
	})

	It("rejects a negative max-node-provision-time duration", func() {
		cmd, args, _ := newHostedCpEditCommand()
		Expect(cmd.Flags().Set("max-node-provision-time", "-17m")).To(Succeed())

		err := ValidateHostedCpPhase1FieldFormats(cmd.Flags(), args)

		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("only positive durations are allowed"))
	})

	It("rejects a negative max-pod-grace-period", func() {
		cmd, args, _ := newHostedCpEditCommand()
		Expect(cmd.Flags().Set("max-pod-grace-period", "-100")).To(Succeed())

		err := ValidateHostedCpPhase1FieldFormats(cmd.Flags(), args)

		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("must be greater or equal to zero"))
	})

	It("rejects a negative max-nodes-total", func() {
		cmd, args, _ := newHostedCpEditCommand()
		Expect(cmd.Flags().Set("max-nodes-total", "-1")).To(Succeed())

		err := ValidateHostedCpPhase1FieldFormats(cmd.Flags(), args)

		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("number must be greater or equal to zero"))
	})

	It("accepts valid values for all three validated fields", func() {
		cmd, args, _ := newHostedCpEditCommand()
		Expect(cmd.Flags().Set("max-node-provision-time", "15m")).To(Succeed())
		Expect(cmd.Flags().Set("max-pod-grace-period", "600")).To(Succeed())
		Expect(cmd.Flags().Set("max-nodes-total", "100")).To(Succeed())

		Expect(ValidateHostedCpPhase1FieldFormats(cmd.Flags(), args)).To(Succeed())
	})

	It("does not validate a field the user did not change", func() {
		cmd, args, _ := newHostedCpEditCommand()
		Expect(cmd.Flags().Set("pod-priority-threshold", "-10")).To(Succeed())

		Expect(ValidateHostedCpPhase1FieldFormats(cmd.Flags(), args)).To(Succeed())
	})
})

// These two specs guard against the local flag-name constants (duplicated here because
// pkg/clusterautoscaler's are unexported, see the comment in clusterautoscaler.go) drifting from the
// canonical list in pkg/clusterautoscaler.
var _ = Describe("local flag name constants stay in sync with pkg/clusterautoscaler", func() {
	It("matches HostedCpPhase1FlagNames", func() {
		Expect([]string{maxNodesTotalFlag, podPriorityThresholdFlag, maxPodGracePeriodFlag, maxNodeProvisionTimeFlag}).
			To(Equal(clusterautoscaler.HostedCpPhase1FlagNames()))
	})

	It("matches HostedCpPhase2ScaleDownFlagNames", func() {
		Expect([]string{
			scaleDownEnabledFlag, scaleDownUnneededTimeFlag, scaleDownUtilizationThresholdFlag,
			scaleDownDelayAfterAddFlag, scaleDownDelayAfterDeleteFlag, scaleDownDelayAfterFailureFlag,
			balancingIgnoredLabelsFlag,
		}).To(Equal(clusterautoscaler.HostedCpPhase2ScaleDownFlagNames()))
	})
})

// This spec guards the actual gap a future flag addition could introduce: ValidateHostedCpAutoscalerFlags
// only checks whether a changed flag is explicitly supported or explicitly rejected, never that every
// flag clusterautoscaler.AddClusterAutoscalerFlags registers is classified as one or the other. A flag
// that fell through both lists would silently no-op on HCP (BuildHostedCpAutoscalerRequest only ever
// reads known flag names) instead of erroring. Rather than add a runtime check for a condition that
// can't currently occur, this asserts the invariant once, here, against the real registered flag set,
// so a future omission fails CI immediately instead of shipping silently.
var _ = Describe("every AddClusterAutoscalerFlags flag is classified for HCP", func() {
	It("has no flag missing from both the supported and rejected lists", func() {
		cmd := &cobra.Command{}
		clusterautoscaler.AddClusterAutoscalerFlags(cmd, "")

		classified := map[string]bool{}
		for _, name := range SupportedHostedCpFlagNames() {
			classified[name] = true
		}
		for _, name := range clusterautoscaler.HostedCpUnsupportedFlagNames() {
			classified[name] = true
		}

		cmd.Flags().VisitAll(func(f *pflag.Flag) {
			Expect(classified).To(HaveKey(f.Name),
				"flag --%s is registered by AddClusterAutoscalerFlags but is classified as neither "+
					"supported nor rejected for HCP edits: add it to one of pkg/clusterautoscaler's "+
					"HostedCp*FlagNames functions", f.Name)
		})
	})

	It("has no classified flag that AddClusterAutoscalerFlags does not actually register", func() {
		cmd := &cobra.Command{}
		clusterautoscaler.AddClusterAutoscalerFlags(cmd, "")

		registered := map[string]bool{}
		cmd.Flags().VisitAll(func(f *pflag.Flag) {
			registered[f.Name] = true
		})

		for _, name := range append(
			clusterautoscaler.HostedCpPhase1FlagNames(),
			append(clusterautoscaler.HostedCpPhase2ScaleDownFlagNames(),
				clusterautoscaler.HostedCpUnsupportedFlagNames()...)...,
		) {
			Expect(registered).To(HaveKey(name),
				"flag --%s is classified for HCP but AddClusterAutoscalerFlags does not register it, "+
					"likely a stale or renamed entry", name)
		}
	})
})

// UpdateFlagHelpForHostedCpSupport silently no-ops (via `if f := cmd.Flags().Lookup(name); f != nil`)
// for any usage-map key that doesn't match a real flag name, so a typo or a rename in
// pkg/clusterautoscaler/flags.go wouldn't fail to compile or panic, it would just leave that one flag's
// help text stale. This asserts the override actually took effect for all 7 flags, rather than asserting
// the key list directly, since the usage map is a function-local literal with nothing to export.
var _ = Describe("UpdateFlagHelpForHostedCpSupport", func() {
	It("removes the Classic-only caveat from all 7 flags it targets", func() {
		cmd, _, _ := newHostedCpEditCommand()
		UpdateFlagHelpForHostedCpSupport(cmd)

		for _, name := range clusterautoscaler.HostedCpPhase2ScaleDownFlagNames() {
			f := cmd.Flags().Lookup(name)
			Expect(f).NotTo(BeNil(), "flag --%s is not registered", name)
			Expect(f.Usage).NotTo(ContainSubstring("Only supported for self-hosted (Classic)"),
				"flag --%s still shows the Classic-only caveat: the usage map key in "+
					"UpdateFlagHelpForHostedCpSupport likely no longer matches this flag's real name", name)
		}
	})
})
