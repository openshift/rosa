// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package autoscaler

import (
	"context"
	"fmt"
	"net/http"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/ghttp"
	cmv1 "github.com/openshift-online/ocm-sdk-go/clustersmgmt/v1"
	. "github.com/openshift-online/ocm-sdk-go/testing"
	"github.com/spf13/cobra"

	hcpautoscaler "github.com/openshift/rosa/internal/cli/clusterautoscaler"
	"github.com/openshift/rosa/pkg/clusterautoscaler"
	"github.com/openshift/rosa/pkg/output"
	"github.com/openshift/rosa/pkg/test"
	. "github.com/openshift/rosa/pkg/test"
)

var _ = Describe("edit autoscaler", func() {

	It("Correctly builds the command", func() {
		cmd := NewEditAutoscalerCommand()
		Expect(cmd).NotTo(BeNil())

		Expect(cmd.Use).To(Equal(use))
		Expect(cmd.Short).To(Equal(short))
		Expect(cmd.Long).To(Equal(long))
		Expect(cmd.Run).NotTo(BeNil())

		Expect(cmd.Flags().Lookup("balance-similar-node-groups")).NotTo(BeNil())
		Expect(cmd.Flags().Lookup("log-verbosity")).NotTo(BeNil())
		Expect(cmd.Flags().Lookup("max-nodes-total")).NotTo(BeNil())
		Expect(cmd.Flags().Lookup("scale-down-enabled")).NotTo(BeNil())
	})

	Context("Edit Autoscaler Runner", func() {

		var t *TestingRuntime

		BeforeEach(func() {
			t = NewTestRuntime()
			output.SetOutput("")
		})

		AfterEach(func() {
			output.SetOutput("")
		})

		It("Returns an error if the cluster does not exist", func() {
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK, FormatClusterList(make([]*cmv1.Cluster, 0))))
			t.SetCluster("cluster", nil)

			runner := EditAutoscalerRunner(&clusterautoscaler.AutoscalerArgs{}, &hcpautoscaler.HostedCpAutoscalerArgs{})
			err := runner(context.Background(), t.RosaRuntime, nil, nil)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(
				Equal("There is no cluster with identifier or name 'cluster'"))
		})

		It("Returns an error if the cluster is not ready", func() {
			cluster := MockCluster(func(c *cmv1.ClusterBuilder) {
				c.State(cmv1.ClusterStateInstalling)
			})

			t.ApiServer.AppendHandlers(
				RespondWithJSON(
					http.StatusOK, FormatClusterList([]*cmv1.Cluster{cluster})))
			t.SetCluster("cluster", nil)

			runner := EditAutoscalerRunner(&clusterautoscaler.AutoscalerArgs{}, &hcpautoscaler.HostedCpAutoscalerArgs{})
			err := runner(context.Background(), t.RosaRuntime, nil, nil)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(
				Equal("Cluster 'cluster' is not yet ready. Current state is 'installing'"))
		})

		It("Returns an error if no autoscaler exists for classic cluster", func() {
			cluster := MockCluster(func(c *cmv1.ClusterBuilder) {
				c.State(cmv1.ClusterStateReady)
			})

			t.ApiServer.AppendHandlers(
				RespondWithJSON(
					http.StatusOK, FormatClusterList([]*cmv1.Cluster{cluster})))
			t.ApiServer.AppendHandlers(
				RespondWithJSON(http.StatusNotFound, "{}"))

			cmd := NewEditAutoscalerCommand()
			t.SetCluster("cluster", nil)

			runner := EditAutoscalerRunner(&clusterautoscaler.AutoscalerArgs{}, &hcpautoscaler.HostedCpAutoscalerArgs{})
			err := runner(context.Background(), t.RosaRuntime, cmd, nil)

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(
				Equal(fmt.Sprintf("No autoscaler for cluster '%s' has been found. "+
					"You should first create it via 'rosa create autoscaler'", "cluster")))
		})

		It("Updates Austoscaler", func() {
			cluster := MockCluster(func(c *cmv1.ClusterBuilder) {
				c.State(cmv1.ClusterStateReady)
			})

			autoscaler := test.MockAutoscaler(func(a *cmv1.ClusterAutoscalerBuilder) {
				a.MaxNodeProvisionTime("10m")
				a.BalancingIgnoredLabels("foo", "bar")
				a.PodPriorityThreshold(10)
				a.LogVerbosity(2)
				a.MaxPodGracePeriod(10)
				a.IgnoreDaemonsetsUtilization(true)
				a.SkipNodesWithLocalStorage(true)
				a.BalanceSimilarNodeGroups(false)

				sd := &cmv1.AutoscalerScaleDownConfigBuilder{}
				sd.Enabled(true)
				sd.DelayAfterFailure("10m")
				sd.DelayAfterAdd("5m")
				sd.DelayAfterDelete("20m")
				sd.UnneededTime("25m")
				sd.UtilizationThreshold("0.5")
				a.ScaleDown(sd)

				rl := &cmv1.AutoscalerResourceLimitsBuilder{}
				rl.MaxNodesTotal(10)

				mem := &cmv1.ResourceRangeBuilder{}
				mem.Max(10).Min(5)
				rl.Memory(mem)

				cores := &cmv1.ResourceRangeBuilder{}
				cores.Min(20).Max(30)
				rl.Cores(cores)

				gpus := &cmv1.AutoscalerResourceLimitsGPULimitBuilder{}
				gpus.Type("nvidia.com/gpu")

				gpuRR := &cmv1.ResourceRangeBuilder{}
				gpuRR.Max(20).Min(10)
				gpus.Range(gpuRR)

				rl.GPUS(gpus)
				a.ResourceLimits(rl)
			})

			t.ApiServer.AppendHandlers(
				RespondWithJSON(
					http.StatusOK, FormatClusterList([]*cmv1.Cluster{cluster})))
			t.ApiServer.RouteToHandler(http.MethodGet,
				fmt.Sprintf("/api/clusters_mgmt/v1/clusters/%s/autoscaler", cluster.ID()),
				RespondWithJSON(http.StatusOK, FormatResource(autoscaler)))
			t.ApiServer.RouteToHandler(http.MethodPatch,
				fmt.Sprintf("/api/clusters_mgmt/v1/clusters/%s/autoscaler", cluster.ID()),
				CombineHandlers(
					RespondWithJSON(http.StatusOK, FormatResource(autoscaler)),
					VerifyJQ(`.log_verbosity`, 1.0),
					VerifyJQ(`.resource_limits.max_nodes_total`, 20.0),
					VerifyJQ(`.resource_limits.cores.max`, 30.0),
				))
			args := &clusterautoscaler.AutoscalerArgs{}
			args.ScaleDown.UtilizationThreshold = 0.5
			args.LogVerbosity = 1
			args.ResourceLimits.MaxNodesTotal = 20
			runner := EditAutoscalerRunner(args, &hcpautoscaler.HostedCpAutoscalerArgs{})
			cmd := NewEditAutoscalerCommand()
			cmd.Flags().Set("log-verbosity", "1")
			cmd.Flags().Set("max-nodes-total", "20")
			t.SetCluster("cluster", nil)
			err := runner(context.Background(), t.RosaRuntime, cmd, nil)
			Expect(err).NotTo(HaveOccurred())
		})

		It("Unsupported flags are blocked when using Hosted CP cluster for autoscaler", func() {
			cmd := NewEditAutoscalerCommand()
			cmd.Flags().Set("balance-similar-node-groups", "true")

			err := hcpautoscaler.ValidateHostedCpAutoscalerFlags(cmd)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("balance-similar-node-groups"))

			cmd = NewEditAutoscalerCommand()
			cmd.Flags().Set("max-cores", "10")

			err = hcpautoscaler.ValidateHostedCpAutoscalerFlags(cmd)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("max-cores"))
		})

		It("Supported Phase-1 and Phase-2 flags work for Hosted CP cluster autoscaler", func() {
			cmd := NewEditAutoscalerCommand()
			cmd.Flags().Set("max-nodes-total", "10")
			cmd.Flags().Set("max-pod-grace-period", "800")
			cmd.Flags().Set("max-node-provision-time", "10s")
			cmd.Flags().Set("pod-priority-threshold", "-8")

			Expect(hcpautoscaler.ValidateHostedCpAutoscalerFlags(cmd)).To(Succeed())

			cmd = NewEditAutoscalerCommand()
			cmd.Flags().Set("scale-down-enabled", "false")
			Expect(hcpautoscaler.ValidateHostedCpAutoscalerFlags(cmd)).To(Succeed())

			cmd = NewEditAutoscalerCommand()
			cmd.Flags().Set("kube-client-burst", "300")
			Expect(hcpautoscaler.ValidateHostedCpAutoscalerFlags(cmd)).To(Succeed())
		})

		It("Rejects HCP-only flags on a Classic cluster", func() {
			cluster := MockCluster(func(c *cmv1.ClusterBuilder) {
				c.State(cmv1.ClusterStateReady)
			})
			autoscaler := test.MockAutoscaler(func(a *cmv1.ClusterAutoscalerBuilder) {})

			t.ApiServer.AppendHandlers(
				RespondWithJSON(http.StatusOK, FormatClusterList([]*cmv1.Cluster{cluster})))
			t.ApiServer.RouteToHandler(http.MethodGet,
				fmt.Sprintf("/api/clusters_mgmt/v1/clusters/%s/autoscaler", cluster.ID()),
				RespondWithJSON(http.StatusOK, FormatResource(autoscaler)))

			cmd := NewEditAutoscalerCommand()
			cmd.Flags().Set("expanders", "Priority")
			t.SetCluster("cluster", nil)

			runner := EditAutoscalerRunner(&clusterautoscaler.AutoscalerArgs{}, &hcpautoscaler.HostedCpAutoscalerArgs{})
			err := runner(context.Background(), t.RosaRuntime, cmd, nil)

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("expanders"))
			Expect(err.Error()).To(ContainSubstring("Hosted Control Plane"))
		})

		It("Sends a sparse request for a Hosted Control Plane cluster", func() {
			cluster := MockCluster(func(c *cmv1.ClusterBuilder) {
				c.State(cmv1.ClusterStateReady)
				c.Hypershift(cmv1.NewHypershift().Enabled(true))
			})

			autoscaler := test.MockAutoscaler(func(a *cmv1.ClusterAutoscalerBuilder) {
				a.MaxPodGracePeriod(600)

				sd := &cmv1.AutoscalerScaleDownConfigBuilder{}
				sd.Enabled(true)
				sd.UnneededTime("10m")
				a.ScaleDown(sd)
			})

			t.ApiServer.AppendHandlers(
				RespondWithJSON(http.StatusOK, FormatClusterList([]*cmv1.Cluster{cluster})))
			// No GET handler: the HCP edit path never fetches the current autoscaler, it only sends
			// the fields the user changed.
			t.ApiServer.RouteToHandler(http.MethodPatch,
				fmt.Sprintf("/api/clusters_mgmt/v1/clusters/%s/autoscaler", cluster.ID()),
				CombineHandlers(
					RespondWithJSON(http.StatusOK, FormatResource(autoscaler)),
					VerifyJQ(`.scale_down.enabled`, false),
					// A sparse request for --scale-down-enabled=false must carry no other scale_down
					// field, and must not touch any field outside scale_down.
					VerifyJQ(`.scale_down.unneeded_time`, nil),
					VerifyJQ(`.max_pod_grace_period`, nil),
				))

			// Register flags the same way NewEditAutoscalerCommand does, so the args this test sets via
			// --scale-down-enabled=false are the exact same struct BuildHostedCpAutoscalerRequest reads
			// from, not a disconnected stand-in that only coincidentally matches the zero value.
			cmd := &cobra.Command{}
			args := clusterautoscaler.AddClusterAutoscalerFlags(cmd, argsPrefix)
			hostedCpArgs := hcpautoscaler.AddHostedCpAutoscalerFlags(cmd)
			cmd.Flags().Set("scale-down-enabled", "false")
			t.SetCluster("cluster", nil)

			runner := EditAutoscalerRunner(args, hostedCpArgs)
			err := runner(context.Background(), t.RosaRuntime, cmd, nil)
			Expect(err).NotTo(HaveOccurred())
		})

		It("Rejects a malformed Phase-1 field for a Hosted Control Plane cluster without calling the API",
			func() {
				cluster := MockCluster(func(c *cmv1.ClusterBuilder) {
					c.State(cmv1.ClusterStateReady)
					c.Hypershift(cmv1.NewHypershift().Enabled(true))
				})

				t.ApiServer.AppendHandlers(
					RespondWithJSON(http.StatusOK, FormatClusterList([]*cmv1.Cluster{cluster})))
				// No GET or PATCH handler is registered: a request reaching the API at all, for any
				// reason, fails this test.

				cmd := &cobra.Command{}
				args := clusterautoscaler.AddClusterAutoscalerFlags(cmd, argsPrefix)
				hostedCpArgs := hcpautoscaler.AddHostedCpAutoscalerFlags(cmd)
				cmd.Flags().Set("max-node-provision-time", "16")
				t.SetCluster("cluster", nil)

				runner := EditAutoscalerRunner(args, hostedCpArgs)
				err := runner(context.Background(), t.RosaRuntime, cmd, nil)

				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("missing unit in duration"))
			})
	})
})
