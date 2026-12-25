// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package ocm

import (
	"bytes"

	. "github.com/onsi/ginkgo/v2/dsl/core"
	. "github.com/onsi/gomega"
	cmv1 "github.com/openshift-online/ocm-sdk-go/clustersmgmt/v1"
)

var _ = Describe("BuildClusterAutoscaler", func() {
	It("sends every field unconditionally, even when only one is set (dense body)", func() {
		// A Classic edit always sends the full config: GetAutoscalerOptions/PrefillAutoscalerArgs
		// populate every field before this builder runs, so this builder has no notion of "the user
		// didn't type this flag" and must not grow one. Unlike the HCP path
		// (internal/cli/clusterautoscaler.BuildHostedCpAutoscalerRequest), there is no sparse variant.
		config := &AutoscalerConfig{}
		config.ScaleDown.Enabled = true

		object, err := BuildClusterAutoscaler(config).Build()
		Expect(err).NotTo(HaveOccurred())

		var buf bytes.Buffer
		Expect(cmv1.MarshalClusterAutoscaler(object, &buf)).To(Succeed())
		body := buf.String()

		for _, field := range []string{
			"balance_similar_node_groups",
			"skip_nodes_with_local_storage",
			"log_verbosity",
			"max_pod_grace_period",
			"pod_priority_threshold",
			"ignore_daemonsets_utilization",
			"max_node_provision_time",
			"balancing_ignored_labels",
			"resource_limits",
			"scale_down",
		} {
			Expect(body).To(ContainSubstring(field),
				"BuildClusterAutoscaler must always include %q, even when unset, "+
					"because Classic sends a dense body", field)
		}

		// scale_down itself must be fully dense too: every subfield present, not just the one set.
		for _, field := range []string{
			"enabled", "unneeded_time", "utilization_threshold",
			"delay_after_add", "delay_after_delete", "delay_after_failure",
		} {
			Expect(body).To(ContainSubstring(field),
				"BuildClusterAutoscaler's scale_down block must always include %q", field)
		}
	})
})
