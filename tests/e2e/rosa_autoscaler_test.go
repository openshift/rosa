// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package e2e

import (
	"fmt"
	"strconv"

	. "github.com/onsi/ginkgo/v2"
	"github.com/onsi/ginkgo/v2/types"
	. "github.com/onsi/gomega"

	"github.com/openshift/rosa/pkg/helper/versions"
	"github.com/openshift/rosa/tests/ci/labels"
	"github.com/openshift/rosa/tests/utils/config"
	"github.com/openshift/rosa/tests/utils/exec/rosacli"
	"github.com/openshift/rosa/tests/utils/handler"
	"github.com/openshift/rosa/tests/utils/helper"
)

// autoscalerPhase2MinVersion is the floor OCP version for Phase-2 cluster autoscaler options
// (scale-down, expanders, balancing-ignored-labels, max-free-difference-ratio, kube-client-qps,
// kube-client-burst) on Hosted Control Plane clusters. Clusters Service is authoritative for this
// gate; these helpers only decide whether a given e2e case is meaningful to run.
const autoscalerPhase2MinVersion = "4.20.0-0.a"

func clusterSupportsAutoscalerPhase2(clusterService rosacli.ClusterService, clusterID string) bool {
	version, err := clusterService.GetClusterVersion(clusterID)
	Expect(err).ToNot(HaveOccurred())
	supported, err := versions.IsGreaterThanOrEqual(version.RawID, autoscalerPhase2MinVersion)
	Expect(err).ToNot(HaveOccurred())
	return supported
}

func skipIfAutoscalerPhase2Unsupported(clusterService rosacli.ClusterService, clusterID string) {
	if !clusterSupportsAutoscalerPhase2(clusterService, clusterID) {
		Skip("Phase-2 cluster autoscaler options require OCP 4.20 or newer")
	}
}

var _ = Describe("Autoscaler", labels.Feature.Autoscaler, func() {

	var rosaClient *rosacli.Client
	var clusterService rosacli.ClusterService
	var clusterConfig *config.ClusterConfig
	var hostedCluster bool
	var err error

	BeforeEach(func() {
		Expect(clusterID).ToNot(BeEmpty(), "Cluster ID is empty, please export the env variable CLUSTER_ID")
		rosaClient = rosacli.NewClient()
		clusterService = rosaClient.Cluster

		hostedCluster, err = clusterService.IsHostedCPCluster(clusterID)
		Expect(err).ToNot(HaveOccurred())

		clusterConfig, err = config.ParseClusterProfile()
		Expect(err).ToNot(HaveOccurred())
	})
	Describe("autoscaler testing on hosted-cp cluster", func() {
		oldAutoscaler := rosacli.Autoscaler{}
		BeforeEach(func() {
			By("Skip testing if the cluster is not a hosted-cp cluster")
			if !hostedCluster {
				SkipNotHosted()
			}

			By("Record the default autoscaler of the hosted-cp cluster")
			rosaClient.Runner.YamlFormat()
			yamlOutput, err := rosaClient.AutoScaler.DescribeAutoScaler(clusterID)
			Expect(err).ToNot(HaveOccurred())
			rosaClient.Runner.UnsetFormat()

			oldAutoscaler = rosacli.Autoscaler{}
			err = rosaClient.Parser.TextData.Input(yamlOutput).Parse().YamlToObj(&oldAutoscaler)
			Expect(err).ToNot(HaveOccurred())
		})
		AfterEach(func() {
			// A skipped spec never edited anything, so there is nothing to clear: skip the reset too,
			// rather than let DeleteAutoScaler run anyway and clear a configuration this test didn't
			// touch (Ginkgo still runs this AfterEach after a skip, whether from the BeforeEach above
			// for a non-hosted cluster, or mid-test from a Phase-2 version-gate skip).
			if CurrentSpecReport().State == types.SpecStateSkipped {
				return
			}

			By("Reset the autoscaler to its default values")
			// rosa delete autoscaler resets an HCP autoscaler to Clusters Service defaults instead of
			// removing it. This resets every field, Phase-1 and Phase-2, so every test in this block
			// starts from the same known state regardless of what the previous test changed.
			_, err := rosaClient.AutoScaler.DeleteAutoScaler(clusterID)
			Expect(err).ToNot(HaveOccurred())
		})
		It("Validation info/error about the MaxNodeLimit and MaxNodeLimitation - [id:79848]",
			labels.Critical, labels.Runtime.Day2, labels.FedRAMP,
			func() {
				profile := handler.LoadProfileYamlFileByENV()
				if !profile.ClusterConfig.NetworkingSet {
					Skip("Skip this case as network configuration makes the MaxNodeLimitation less then the default maximum number since OCM-13822")
				}
				var (
					minReplicas     string
					maxReplicas     string
					replicas        string
					maxNodesTotal   string
					machinepoolName string
				)
				By("Edit the autoscaler with a custom testing max-nodes-total value")
				maxNodesTotal = "100"
				_, err := rosaClient.AutoScaler.EditAutoScaler(clusterID,
					"--max-nodes-total", maxNodesTotal,
				)
				Expect(err).ToNot(HaveOccurred())

				By("Try to create a new machinepool with settings to trigger the messages")
				minReplicas = "100"
				maxReplicas = "100"
				machinepoolName = helper.GenerateRandomName("mp74430", 2)
				output, err := rosaClient.MachinePool.CreateMachinePool(clusterID,
					machinepoolName,
					"--enable-autoscaling",
					"--min-replicas", minReplicas,
					"--max-replicas", maxReplicas,
				)
				Expect(err).ToNot(HaveOccurred())
				defer func() {
					By("Delete the additional machinepool")
					_, err = rosaClient.MachinePool.DeleteMachinePool(
						clusterID,
						machinepoolName)
					Expect(err).ToNot(HaveOccurred())
				}()
				Expect(output.String()).To(ContainSubstring(
					"Scaling max replicas to the maximum allowed value is subject to",
				))
				Expect(output.String()).To(ContainSubstring(
					"Actual maximum replicas can be lowered, since",
				))
				Expect(output.String()).To(ContainSubstring(
					"Actual total nodes in the cluster will be more than",
				))

				By("Edit additional machinepool with replicas to trigger the messages")
				replicas = "100"
				output, err = rosaClient.MachinePool.EditMachinePool(clusterID,
					machinepoolName,
					"--enable-autoscaling=false",
					"--replicas", replicas,
				)
				Expect(err).ToNot(HaveOccurred())
				Expect(output.String()).ToNot(ContainSubstring(
					"Scaling max replicas to the maximum allowed value is subject to",
				))
				Expect(output.String()).To(ContainSubstring(
					"Actual maximum replicas can be lowered, since",
				))
				Expect(output.String()).To(ContainSubstring(
					"Actual total nodes in the cluster will be more than",
				))

				By("Edit the additional machinepool with settings not to trigger the messages")
				minReplicas = "3"
				maxReplicas = "3"
				output, err = rosaClient.MachinePool.EditMachinePool(clusterID,
					machinepoolName,
					"--enable-autoscaling",
					"--min-replicas", minReplicas,
					"--max-replicas", maxReplicas,
				)
				Expect(err).ToNot(HaveOccurred())
				Expect(output.String()).To(ContainSubstring(
					"Scaling max replicas to the maximum allowed value is subject to",
				))

				By("Check the validation of maximum allowed nodes by replicas")
				replicas = "500"
				_, err = rosaClient.MachinePool.EditMachinePool(clusterID,
					machinepoolName,
					"--replicas", replicas,
					"--enable-autoscaling=false",
				)
				helper.ExpectErrorWithMessage(err, "exceeds the maximum allowed '500'")
				By("Check the validation of maximum allowed nodes by minReplicas")
				minReplicas = "500"
				maxReplicas = "500"
				_, err = rosaClient.MachinePool.EditMachinePool(clusterID,
					machinepoolName,
					"--enable-autoscaling",
					"--min-replicas", minReplicas,
					"--max-replicas", maxReplicas,
				)
				helper.ExpectErrorWithMessage(err, "exceeds the maximum allowed '500'")
			})

		It("Edit/describe hosted-cp cluster autoscaler and validations for autoscaler operations - [id:79846]",
			labels.Critical, labels.Runtime.Day2, labels.FedRAMP,
			func() {
				By("Check Validation for max-node-provision-time")
				mnptValidationMap := map[string]string{
					"16":   "missing unit in duration",
					"-17m": "only positive durations are allowed",
					"50o":  "unknown unit",
					"10m":  "value should be between 15m and 60m",
					"70m":  "value should be between 15m and 60m",
					"2h":   "value should be between 15m and 60m",
				}
				for mnpt, expectedMsg := range mnptValidationMap {
					_, err := rosaClient.AutoScaler.EditAutoScaler(clusterID,
						"--max-nodes-total", strconv.Itoa(oldAutoscaler.ResourcesLimits.MaxNodesTotal),
						"--pod-priority-threshold", strconv.Itoa(oldAutoscaler.PodPriorityThresold),
						"--max-node-provision-time", mnpt,
						"--max-pod-grace-period", strconv.Itoa(oldAutoscaler.MaxPodGracePeriod),
					)
					helper.ExpectErrorWithMessage(err, expectedMsg)
				}
				By("Check Validation for pod-priority-threshold")
				pptValidationMap := map[string]string{
					"-11.1":      "must be an integer",
					"1000000003": "value should be between -21474836485 and 1000000000",
				}
				for ppt, expectedMsg := range pptValidationMap {
					_, err := rosaClient.AutoScaler.EditAutoScaler(clusterID,
						"--max-nodes-total", strconv.Itoa(oldAutoscaler.ResourcesLimits.MaxNodesTotal),
						"--pod-priority-threshold", ppt,
						"--max-node-provision-time", oldAutoscaler.MaxNodeProvisionTime,
						"--max-pod-grace-period", strconv.Itoa(oldAutoscaler.MaxPodGracePeriod),
					)
					helper.ExpectErrorWithMessage(err, expectedMsg)
				}

				By("Check Validation for max-pod-grace-period")
				mpgpValidationMap := map[string]string{
					"-100":  "must be greater or equal to zero",
					"700.1": "must be an integer",
					"500":   "value should be larger than 600",
				}
				for mpgp, expectedMsg := range mpgpValidationMap {
					_, err := rosaClient.AutoScaler.EditAutoScaler(clusterID,
						"--max-nodes-total", strconv.Itoa(oldAutoscaler.ResourcesLimits.MaxNodesTotal),
						"--pod-priority-threshold", strconv.Itoa(oldAutoscaler.PodPriorityThresold),
						"--max-node-provision-time", oldAutoscaler.MaxNodeProvisionTime,
						"--max-pod-grace-period", mpgp,
					)
					helper.ExpectErrorWithMessage(err, expectedMsg)
				}

				By("Check Validation for max-nodes-total")
				mntValidationMap := map[string]string{
					"-1":  "number must be greater or equal to zero",
					"499": "exceeds the maximum allowed '500'",
				}
				for mnt, expectedMsg := range mntValidationMap {
					_, err := rosaClient.AutoScaler.EditAutoScaler(clusterID,
						"--max-nodes-total", mnt,
						"--pod-priority-threshold", strconv.Itoa(oldAutoscaler.PodPriorityThresold),
						"--max-node-provision-time", oldAutoscaler.MaxNodeProvisionTime,
						"--max-pod-grace-period", strconv.Itoa(oldAutoscaler.MaxPodGracePeriod),
					)
					helper.ExpectErrorWithMessage(err, expectedMsg)
				}
				By("Check Validation for unsupported flags")
				// log-verbosity remains Classic-only after Phase-2: it is not in the Phase-2 field set,
				// so it still hits the rejected list. The supported-flags list grew from 4 to 15 with
				// Phase-2 (scale-down, balancing-ignored-labels, expanders, max-free-difference-ratio,
				// kube-client-qps, kube-client-burst), so only check for representative old and new
				// entries rather than the full exact list, which is an implementation detail.
				_, err = rosaClient.AutoScaler.EditAutoScaler(clusterID,
					"--log-verbosity", "2",
					"--pod-priority-threshold", strconv.Itoa(oldAutoscaler.PodPriorityThresold),
					"--max-node-provision-time", oldAutoscaler.MaxNodeProvisionTime,
					"--max-pod-grace-period", strconv.Itoa(oldAutoscaler.MaxPodGracePeriod),
					"--max-nodes-total", strconv.Itoa(oldAutoscaler.ResourcesLimits.MaxNodesTotal),
				)
				helper.ExpectErrorWithMessage(err, "Unable to use flag '--log-verbosity'")
				Expect(err.Error()).To(ContainSubstring("Supported flags are:"))
				Expect(err.Error()).To(ContainSubstring("'--max-nodes-total'"))
				Expect(err.Error()).To(ContainSubstring("'--max-pod-grace-period'"))
				Expect(err.Error()).To(ContainSubstring("'--max-node-provision-time'"))
				Expect(err.Error()).To(ContainSubstring("'--pod-priority-threshold'"))
				Expect(err.Error()).To(ContainSubstring("'--scale-down-enabled'"))
				Expect(err.Error()).To(ContainSubstring("'--balancing-ignored-labels'"))
				Expect(err.Error()).To(ContainSubstring("'--expanders'"))
				Expect(err.Error()).To(ContainSubstring("'--max-free-difference-ratio'"))
				Expect(err.Error()).To(ContainSubstring("'--kube-client-qps'"))
				Expect(err.Error()).To(ContainSubstring("'--kube-client-burst'"))

				By("Try to create a new autoscaler")
				_, err = rosaClient.AutoScaler.CreateAutoScaler(clusterID)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(
					ContainSubstring(
						"Hosted Control Plane clusters do not support cluster-autoscaler configuration"),
				)

				By("Try to edit the autoscaler in interactive mode")
				_, err = rosaClient.AutoScaler.EditAutoScaler(
					clusterID,
					"-i",
				)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(
					ContainSubstring(
						"Editing a Hosted Control Plane cluster autoscaler does not support interactive mode"),
				)
				By("Edit the autoscaler with custom values")
				podPriorityThreshold := "1000"
				maxNodeProvisionTime := "50m"
				maxPodGracePeriod := "700"
				maxNodesTotal := "100"
				_, err = rosaClient.AutoScaler.EditAutoScaler(clusterID,
					"--pod-priority-threshold", podPriorityThreshold,
					"--max-node-provision-time", maxNodeProvisionTime,
					"--max-pod-grace-period", maxPodGracePeriod,
					"--max-nodes-total", maxNodesTotal,
				)
				Expect(err).ToNot(HaveOccurred())

				By("Describe the autoscaler to check the edited values")
				rosaClient.Runner.YamlFormat()
				yamlOutput, err := rosaClient.AutoScaler.DescribeAutoScaler(clusterID)
				Expect(err).ToNot(HaveOccurred())
				rosaClient.Runner.UnsetFormat()

				costomAutoscalerConfig := rosacli.Autoscaler{}
				err = rosaClient.Parser.TextData.Input(yamlOutput).Parse().YamlToObj(&costomAutoscalerConfig)
				Expect(err).ToNot(HaveOccurred())

				Expect(strconv.Itoa(costomAutoscalerConfig.PodPriorityThresold)).To(Equal(podPriorityThreshold))
				Expect(costomAutoscalerConfig.MaxNodeProvisionTime).To(Equal(maxNodeProvisionTime))
				Expect(strconv.Itoa(costomAutoscalerConfig.MaxPodGracePeriod)).To(Equal(maxPodGracePeriod))
				Expect(strconv.Itoa(costomAutoscalerConfig.ResourcesLimits.MaxNodesTotal)).To(Equal(maxNodesTotal))
			})

		It("Edit and describe all Phase-2 autoscaler options for hosted-cp cluster - [id:ROSAENG-74229-01]",
			labels.Critical, labels.Runtime.Day2, labels.FedRAMP,
			func() {
				skipIfAutoscalerPhase2Unsupported(clusterService, clusterID)

				By("Edit the autoscaler with every Phase-2 flag")
				_, err := rosaClient.AutoScaler.EditAutoScaler(clusterID,
					"--scale-down-enabled",
					"--scale-down-unneeded-time", "10m",
					"--scale-down-utilization-threshold", "0.5",
					"--scale-down-delay-after-add", "10m",
					"--scale-down-delay-after-delete", "0s",
					"--scale-down-delay-after-failure", "3m",
					"--balancing-ignored-labels", "custom.label/zone",
					"--expanders", "Priority,LeastWaste",
					"--max-free-difference-ratio", "0.1",
					"--kube-client-qps", "200",
					"--kube-client-burst", "300",
				)
				Expect(err).ToNot(HaveOccurred())

				By("Describe the autoscaler and check every Phase-2 value")
				rosaClient.Runner.YamlFormat()
				yamlOutput, err := rosaClient.AutoScaler.DescribeAutoScaler(clusterID)
				Expect(err).ToNot(HaveOccurred())
				rosaClient.Runner.UnsetFormat()

				autoscaler := rosacli.Autoscaler{}
				err = rosaClient.Parser.TextData.Input(yamlOutput).Parse().YamlToObj(&autoscaler)
				Expect(err).ToNot(HaveOccurred())

				Expect(autoscaler.ScaleDown.Enabled).To(Equal(true))
				Expect(autoscaler.ScaleDown.UnneededTime).To(Equal("10m"))
				Expect(autoscaler.ScaleDown.UtilizationThreshold).To(Equal("0.5"))
				Expect(autoscaler.ScaleDown.DelayAfterAdd).To(Equal("10m"))
				Expect(autoscaler.ScaleDown.DelayAfterDelete).To(Equal("0s"))
				Expect(autoscaler.ScaleDown.DelayAfterFailure).To(Equal("3m"))
				Expect(autoscaler.BalancingIgnoredLabels).To(ContainElement("custom.label/zone"))
				// Expander order is significant: the autoscaler tries the first expander first.
				Expect(autoscaler.Expanders).To(Equal([]string{"Priority", "LeastWaste"}))
				Expect(autoscaler.MaxFreeDifferenceRatio).To(Equal("0.1"))
				Expect(autoscaler.KubeClientQPS).To(Equal(200))
				Expect(autoscaler.KubeClientBurst).To(Equal(300))
			})

		It("Editing a single Phase-1 field does not change any other HCP autoscaler field - "+
			"[id:ROSAENG-74229-02]",
			labels.Critical, labels.Runtime.Day2, labels.FedRAMP,
			func() {
				// Unlike the other cases in this Describe block, this does not skip on clusters older
				// than 4.20. Phase-1 fields have no version floor, and this specifically proves the HCP
				// edit path's move from a dense, GET-then-merge request to a sparse one did not regress
				// the 4 fields that worked before Phase-2 existed. Where the cluster does support
				// Phase-2, the baseline below also configures those fields, to additionally prove the
				// sparse body does not clear them either.
				By("Configure a non-default baseline")
				baselineFlags := []string{
					"--max-pod-grace-period", "610",
					"--pod-priority-threshold", "-5",
					"--max-node-provision-time", "20m",
				}
				if clusterSupportsAutoscalerPhase2(clusterService, clusterID) {
					baselineFlags = append(baselineFlags,
						"--scale-down-enabled",
						"--scale-down-unneeded-time", "11m",
						"--balancing-ignored-labels", "baseline.label/zone",
						"--expanders", "LeastWaste,Priority",
						"--max-free-difference-ratio", "0.2",
						"--kube-client-qps", "150",
						"--kube-client-burst", "250",
					)
				}
				_, err := rosaClient.AutoScaler.EditAutoScaler(clusterID, baselineFlags...)
				Expect(err).ToNot(HaveOccurred())

				By("Describe the autoscaler before the single-field edit")
				rosaClient.Runner.YamlFormat()
				yamlOutput, err := rosaClient.AutoScaler.DescribeAutoScaler(clusterID)
				Expect(err).ToNot(HaveOccurred())
				rosaClient.Runner.UnsetFormat()

				before := rosacli.Autoscaler{}
				err = rosaClient.Parser.TextData.Input(yamlOutput).Parse().YamlToObj(&before)
				Expect(err).ToNot(HaveOccurred())

				By("Edit only max-nodes-total")
				newMaxNodesTotal := before.ResourcesLimits.MaxNodesTotal + 1
				_, err = rosaClient.AutoScaler.EditAutoScaler(clusterID,
					"--max-nodes-total", strconv.Itoa(newMaxNodesTotal),
				)
				Expect(err).ToNot(HaveOccurred())

				By("Describe the autoscaler after the single-field edit")
				rosaClient.Runner.YamlFormat()
				yamlOutput, err = rosaClient.AutoScaler.DescribeAutoScaler(clusterID)
				Expect(err).ToNot(HaveOccurred())
				rosaClient.Runner.UnsetFormat()

				after := rosacli.Autoscaler{}
				err = rosaClient.Parser.TextData.Input(yamlOutput).Parse().YamlToObj(&after)
				Expect(err).ToNot(HaveOccurred())

				By("Check that only max-nodes-total changed")
				Expect(after.ResourcesLimits.MaxNodesTotal).To(Equal(newMaxNodesTotal))
				Expect(after.MaxPodGracePeriod).To(Equal(before.MaxPodGracePeriod))
				Expect(after.PodPriorityThresold).To(Equal(before.PodPriorityThresold))
				Expect(after.MaxNodeProvisionTime).To(Equal(before.MaxNodeProvisionTime))
				Expect(after.ScaleDown).To(Equal(before.ScaleDown))
				Expect(after.BalancingIgnoredLabels).To(Equal(before.BalancingIgnoredLabels))
				Expect(after.Expanders).To(Equal(before.Expanders))
				Expect(after.MaxFreeDifferenceRatio).To(Equal(before.MaxFreeDifferenceRatio))
				Expect(after.KubeClientQPS).To(Equal(before.KubeClientQPS))
				Expect(after.KubeClientBurst).To(Equal(before.KubeClientBurst))
			})

		It("Disabling scale-down on hosted-cp cluster clears only the scale-down block - "+
			"[id:ROSAENG-74229-03]",
			labels.Critical, labels.Runtime.Day2, labels.FedRAMP,
			func() {
				skipIfAutoscalerPhase2Unsupported(clusterService, clusterID)

				By("Configure scale-down settings")
				_, err := rosaClient.AutoScaler.EditAutoScaler(clusterID,
					"--scale-down-enabled",
					"--scale-down-unneeded-time", "10m",
					"--scale-down-utilization-threshold", "0.5",
					"--scale-down-delay-after-add", "10m",
					"--scale-down-delay-after-delete", "0s",
					"--scale-down-delay-after-failure", "3m",
				)
				Expect(err).ToNot(HaveOccurred())

				By("Disable scale-down")
				// This is the case most likely to ship broken: Clusters Service rejects a request that
				// both disables scale-down and carries a scale-down subfield, so the sparse HCP request
				// must carry only {"scale_down":{"enabled":false}} here, nothing else.
				_, err = rosaClient.AutoScaler.EditAutoScaler(clusterID, "--scale-down-enabled=false")
				Expect(err).ToNot(HaveOccurred())

				By("Describe the autoscaler and check scale-down shows only Enabled: No")
				rosaClient.Runner.YamlFormat()
				yamlOutput, err := rosaClient.AutoScaler.DescribeAutoScaler(clusterID)
				Expect(err).ToNot(HaveOccurred())
				rosaClient.Runner.UnsetFormat()

				autoscaler := rosacli.Autoscaler{}
				err = rosaClient.Parser.TextData.Input(yamlOutput).Parse().YamlToObj(&autoscaler)
				Expect(err).ToNot(HaveOccurred())

				Expect(autoscaler.ScaleDown.Enabled).To(Equal(false))
				Expect(autoscaler.ScaleDown.UnneededTime).To(BeEmpty())
				Expect(autoscaler.ScaleDown.UtilizationThreshold).To(BeEmpty())
				Expect(autoscaler.ScaleDown.DelayAfterAdd).To(BeEmpty())
				Expect(autoscaler.ScaleDown.DelayAfterDelete).To(BeEmpty())
				Expect(autoscaler.ScaleDown.DelayAfterFailure).To(BeEmpty())
			})

		It("Clearing balancing-ignored-labels removes all labels on hosted-cp cluster - "+
			"[id:ROSAENG-74229-04]",
			labels.Critical, labels.Runtime.Day2, labels.FedRAMP,
			func() {
				skipIfAutoscalerPhase2Unsupported(clusterService, clusterID)

				By("Set balancing-ignored-labels")
				_, err := rosaClient.AutoScaler.EditAutoScaler(clusterID,
					"--balancing-ignored-labels", "a,b",
				)
				Expect(err).ToNot(HaveOccurred())

				By("Clear balancing-ignored-labels")
				_, err = rosaClient.AutoScaler.EditAutoScaler(clusterID,
					"--balancing-ignored-labels", "",
				)
				Expect(err).ToNot(HaveOccurred())

				By("Describe the autoscaler and check no labels remain")
				rosaClient.Runner.YamlFormat()
				yamlOutput, err := rosaClient.AutoScaler.DescribeAutoScaler(clusterID)
				Expect(err).ToNot(HaveOccurred())
				rosaClient.Runner.UnsetFormat()

				autoscaler := rosacli.Autoscaler{}
				err = rosaClient.Parser.TextData.Input(yamlOutput).Parse().YamlToObj(&autoscaler)
				Expect(err).ToNot(HaveOccurred())

				Expect(autoscaler.BalancingIgnoredLabels).To(BeEmpty())
			})

		It("Resetting hosted-cp autoscaler restores default values - [id:ROSAENG-74229-05]",
			labels.Critical, labels.Runtime.Day2, labels.FedRAMP,
			func() {
				skipIfAutoscalerPhase2Unsupported(clusterService, clusterID)

				// oldAutoscaler (captured by this Describe block's BeforeEach) is whatever the cluster's
				// autoscaler happened to be at the start of this test, not necessarily Clusters Service's
				// actual defaults: if a prior test's own AfterEach reset didn't fully take effect, or
				// this test runs in isolation (e.g. via --ginkgo.focus), that assumption would be wrong,
				// and resetting would then be compared against the wrong expected values. Reset first and
				// describe the result, to establish the real defaults from Clusters Service itself before
				// changing anything.
				By("Reset the autoscaler and describe it to record the real default values")
				_, err := rosaClient.AutoScaler.DeleteAutoScaler(clusterID)
				Expect(err).ToNot(HaveOccurred())

				rosaClient.Runner.YamlFormat()
				yamlOutput, err := rosaClient.AutoScaler.DescribeAutoScaler(clusterID)
				Expect(err).ToNot(HaveOccurred())
				rosaClient.Runner.UnsetFormat()

				defaults := rosacli.Autoscaler{}
				err = rosaClient.Parser.TextData.Input(yamlOutput).Parse().YamlToObj(&defaults)
				Expect(err).ToNot(HaveOccurred())

				By("Change several values away from their defaults")
				_, err = rosaClient.AutoScaler.EditAutoScaler(clusterID,
					"--max-nodes-total", strconv.Itoa(defaults.ResourcesLimits.MaxNodesTotal+1),
					"--scale-down-enabled=false",
					"--expanders", "LeastWaste",
					"--kube-client-qps", "999",
				)
				Expect(err).ToNot(HaveOccurred())

				// A successful EditAutoScaler call alone doesn't prove the values actually changed. Without
				// this check, a reset that does nothing would still pass the comparison below, since it
				// would just compare defaults against defaults.
				By("Describe the autoscaler and check the changed values actually took effect")
				rosaClient.Runner.YamlFormat()
				yamlOutput, err = rosaClient.AutoScaler.DescribeAutoScaler(clusterID)
				Expect(err).ToNot(HaveOccurred())
				rosaClient.Runner.UnsetFormat()

				changed := rosacli.Autoscaler{}
				err = rosaClient.Parser.TextData.Input(yamlOutput).Parse().YamlToObj(&changed)
				Expect(err).ToNot(HaveOccurred())

				Expect(changed.ResourcesLimits.MaxNodesTotal).To(Equal(defaults.ResourcesLimits.MaxNodesTotal + 1))
				Expect(changed.ScaleDown.Enabled).To(BeFalse())
				Expect(changed.Expanders).To(Equal([]string{"LeastWaste"}))
				Expect(changed.KubeClientQPS).To(Equal(999))
				Expect(changed).NotTo(Equal(defaults))

				By("Reset the autoscaler to its default values again")
				_, err = rosaClient.AutoScaler.DeleteAutoScaler(clusterID)
				Expect(err).ToNot(HaveOccurred())

				By("Describe the autoscaler and check it matches the recorded defaults")
				rosaClient.Runner.YamlFormat()
				yamlOutput, err = rosaClient.AutoScaler.DescribeAutoScaler(clusterID)
				Expect(err).ToNot(HaveOccurred())
				rosaClient.Runner.UnsetFormat()

				reset := rosacli.Autoscaler{}
				err = rosaClient.Parser.TextData.Input(yamlOutput).Parse().YamlToObj(&reset)
				Expect(err).ToNot(HaveOccurred())

				Expect(reset.ResourcesLimits.MaxNodesTotal).To(Equal(defaults.ResourcesLimits.MaxNodesTotal))
				Expect(reset.ScaleDown).To(Equal(defaults.ScaleDown))
				Expect(reset.Expanders).To(Equal(defaults.Expanders))
				Expect(reset.KubeClientQPS).To(Equal(defaults.KubeClientQPS))

				By("Reset again and check it is still successful")
				_, err = rosaClient.AutoScaler.DeleteAutoScaler(clusterID)
				Expect(err).ToNot(HaveOccurred())
			})
	})

	Describe("creation testing", func() {
		BeforeEach(func() {
			By("Skip testing if the cluster is not a Classic cluster")
			if hostedCluster {
				SkipNotClassic()
			}
		})

		It("create/describe/edit/delete cluster autoscaler by rosacli - [id:67275]",
			labels.Critical, labels.Runtime.Day2, labels.FedRAMP,
			func() {
				By("Retrieve help for create/list/describe/delete autoscaler")
				_, err := rosaClient.AutoScaler.CreateAutoScaler(clusterID, "-h")
				Expect(err).ToNot(HaveOccurred())
				_, err = rosaClient.AutoScaler.EditAutoScaler(clusterID, "-h")
				Expect(err).ToNot(HaveOccurred())
				_, err = rosaClient.AutoScaler.RetrieveHelpForDescribe()
				Expect(err).ToNot(HaveOccurred())
				_, err = rosaClient.AutoScaler.RetrieveHelpForDelete()
				Expect(err).ToNot(HaveOccurred())

				By("Check if cluster is autoscaler enabled")
				if clusterConfig.Autoscaler != nil {
					By("Describe the original autoscaler of the cluster")
					rosaClient.Runner.YamlFormat()
					yamlOutput, err := rosaClient.AutoScaler.DescribeAutoScaler(clusterID)
					Expect(err).ToNot(HaveOccurred())
					rosaClient.Runner.UnsetFormat()

					originalAutoscaler := rosacli.Autoscaler{}
					err = rosaClient.Parser.TextData.Input(yamlOutput).Parse().YamlToObj(&originalAutoscaler)
					Expect(err).ToNot(HaveOccurred())

					defer func() {
						By("Create the autoscaler to the cluster")
						resp, err := rosaClient.AutoScaler.CreateAutoScaler(clusterID,
							"--balance-similar-node-groups",
							"--skip-nodes-with-local-storage",
							"--log-verbosity", strconv.Itoa(originalAutoscaler.LogVerbosity),
							"--max-pod-grace-period", strconv.Itoa(originalAutoscaler.MaxPodGracePeriod),
							"--pod-priority-threshold", strconv.Itoa(originalAutoscaler.PodPriorityThresold),
							"--ignore-daemonsets-utilization",
							"--max-node-provision-time", originalAutoscaler.MaxNodeProvisionTime,
							"--balancing-ignored-labels", originalAutoscaler.BalancingIgnoredLabels[0],
							"--max-nodes-total", strconv.Itoa(originalAutoscaler.ResourcesLimits.MaxNodesTotal),
							"--min-cores", strconv.Itoa(originalAutoscaler.ResourcesLimits.Cores.Min),
							"--scale-down-delay-after-add", originalAutoscaler.ScaleDown.DelayAfterAdd,
							"--max-cores", strconv.Itoa(originalAutoscaler.ResourcesLimits.Cores.Max),
							"--min-memory", strconv.Itoa(originalAutoscaler.ResourcesLimits.Memory.Min),
							"--max-memory", strconv.Itoa(originalAutoscaler.ResourcesLimits.Memory.Max),
							"--scale-down-enabled",
							"--scale-down-utilization-threshold", originalAutoscaler.ScaleDown.UtilizationThreshold,
							"--scale-down-delay-after-delete", originalAutoscaler.ScaleDown.DelayAfterDelete,
							"--scale-down-delay-after-failure", originalAutoscaler.ScaleDown.DelayAfterFailure)
						Expect(err).ToNot(HaveOccurred())
						textData := rosaClient.Parser.TextData.Input(resp).Parse().Tip()
						Expect(textData).
							To(
								ContainSubstring("INFO: Successfully created autoscaler configuration for cluster '%s'", clusterID))
					}()
				} else {

					By("Create the autoscaler to the cluster")
					resp, err := rosaClient.AutoScaler.CreateAutoScaler(clusterID,
						"--balance-similar-node-groups",
						"--skip-nodes-with-local-storage",
						"--log-verbosity", "4",
						"--max-pod-grace-period", "0",
						"--pod-priority-threshold", "1",
						"--ignore-daemonsets-utilization",
						"--max-node-provision-time", "10m",
						"--balancing-ignored-labels", "aaa",
						"--max-nodes-total", "100",
						"--min-cores", "0",
						"--scale-down-delay-after-add", "10s",
						"--max-cores", "100",
						"--min-memory", "0",
						"--max-memory", "4096",
						"--scale-down-enabled",
						"--scale-down-utilization-threshold", "0.5",
						"--scale-down-delay-after-delete", "10s",
						"--scale-down-delay-after-failure", "10s",
						"--gpu-limit", "nvidia.com/gpu,0,10",
						"--gpu-limit", "amd.com/gpu,1,5",
						"--scale-down-unneeded-time", "10s")
					Expect(err).ToNot(HaveOccurred())
					textData := rosaClient.Parser.TextData.Input(resp).Parse().Tip()
					Expect(textData).
						To(
							ContainSubstring(
								"INFO: Successfully created autoscaler configuration for cluster '%s'",
								clusterID))

					defer func() {
						By("Delete the autoscaler of the cluster")
						rosaClient.AutoScaler.DeleteAutoScaler(clusterID)
					}()

					By("Describe the autoscaler of the cluster")
					rosaClient.Runner.YamlFormat()
					yamlOutput, err := rosaClient.AutoScaler.DescribeAutoScaler(clusterID)
					Expect(err).ToNot(HaveOccurred())
					rosaClient.Runner.UnsetFormat()

					autoscaler := rosacli.Autoscaler{}
					err = rosaClient.Parser.TextData.Input(yamlOutput).Parse().YamlToObj(&autoscaler)
					Expect(err).ToNot(HaveOccurred())
					Expect(autoscaler.BalanceSimilarNodeGroups).To(Equal(true))
					Expect(autoscaler.SkipNodesWithLocalStorage).To(Equal(true))
					Expect(autoscaler.LogVerbosity).To(Equal(4))
					Expect(autoscaler.BalancingIgnoredLabels).To(ContainElement("aaa"))
					Expect(autoscaler.IgnoreDaemonSetsUtilization).To(Equal(true))
					Expect(autoscaler.MaxNodeProvisionTime).To(Equal("10m"))
					Expect(autoscaler.MaxPodGracePeriod).To(Equal(0))
					Expect(autoscaler.PodPriorityThresold).To(Equal(1))
					Expect(autoscaler.ResourcesLimits.Cores.Min).To(Equal(0))
					Expect(autoscaler.ResourcesLimits.Cores.Max).To(Equal(100))
					Expect(autoscaler.ResourcesLimits.Memory.Min).To(Equal(0))
					Expect(autoscaler.ResourcesLimits.Memory.Max).To(Equal(4096))
					Expect(autoscaler.ResourcesLimits.GPUs[0].Range.Max).To(Equal(10))
					Expect(autoscaler.ResourcesLimits.GPUs[0].Range.Min).To(Equal(0))
					Expect(autoscaler.ResourcesLimits.GPUs[0].Type).To(Equal("nvidia.com/gpu"))
					Expect(autoscaler.ResourcesLimits.GPUs[1].Range.Max).To(Equal(5))
					Expect(autoscaler.ResourcesLimits.GPUs[1].Range.Min).To(Equal(1))
					Expect(autoscaler.ResourcesLimits.GPUs[1].Type).To(Equal("amd.com/gpu"))
					Expect(autoscaler.ResourcesLimits.MaxNodesTotal).To(Equal(100))
					Expect(autoscaler.ScaleDown.DelayAfterAdd).To(Equal("10s"))
					Expect(autoscaler.ScaleDown.DelayAfterDelete).To(Equal("10s"))
					Expect(autoscaler.ScaleDown.DelayAfterFailure).To(Equal("10s"))
					Expect(autoscaler.ScaleDown.Enabled).To(Equal(true))
					Expect(autoscaler.ScaleDown.UnneededTime).To(Equal("10s"))
					Expect(autoscaler.ScaleDown.UtilizationThreshold).To(Equal("0.500000"))

				}

				By("Describe the autoscaler of the cluster and the origin value")
				rosaClient.Runner.YamlFormat()
				yamlOutput, err := rosaClient.AutoScaler.DescribeAutoScaler(clusterID)
				Expect(err).ToNot(HaveOccurred())
				rosaClient.Runner.UnsetFormat()

				oldAutoscaler := rosacli.Autoscaler{}
				err = rosaClient.Parser.TextData.Input(yamlOutput).Parse().YamlToObj(&oldAutoscaler)
				Expect(err).ToNot(HaveOccurred())

				By("Edit the autoscaler of the cluster")
				resp, err := rosaClient.AutoScaler.EditAutoScaler(clusterID, "--ignore-daemonsets-utilization",
					"--min-cores", "0",
					"--max-cores", "10",
					"--scale-down-delay-after-add", "0s",
					"--gpu-limit", "amd.com/gpu,1,5")
				Expect(err).ToNot(HaveOccurred())
				textData := rosaClient.Parser.TextData.Input(resp).Parse().Tip()
				Expect(textData).
					To(
						ContainSubstring("INFO: Successfully updated autoscaler configuration for cluster '%s'",
							clusterID))

				By("Describe autoscaler to check the edited value is correct")
				rosaClient.Runner.YamlFormat()
				yamlOutput, err = rosaClient.AutoScaler.DescribeAutoScaler(clusterID)
				Expect(err).ToNot(HaveOccurred())
				rosaClient.Runner.UnsetFormat()

				autoscaler := rosacli.Autoscaler{}
				err = rosaClient.Parser.TextData.Input(yamlOutput).Parse().YamlToObj(&autoscaler)
				Expect(err).ToNot(HaveOccurred())
				Expect(autoscaler.IgnoreDaemonSetsUtilization).To(Equal(true))
				Expect(autoscaler.ResourcesLimits.Cores.Min).To(Equal(0))
				Expect(autoscaler.ResourcesLimits.Cores.Max).To(Equal(10))
				Expect(autoscaler.ResourcesLimits.GPUs[0].Range.Max).To(Equal(5))
				Expect(autoscaler.ResourcesLimits.GPUs[0].Range.Min).To(Equal(1))
				Expect(autoscaler.ResourcesLimits.GPUs[0].Type).To(Equal("amd.com/gpu"))
				Expect(autoscaler.ScaleDown.DelayAfterAdd).To(Equal("0s"))

				By("Describe autoscaler to check the non-edited value is not changed")
				Expect(autoscaler.BalanceSimilarNodeGroups).To(Equal(oldAutoscaler.BalanceSimilarNodeGroups))
				Expect(autoscaler.SkipNodesWithLocalStorage).To(Equal(oldAutoscaler.SkipNodesWithLocalStorage))
				Expect(autoscaler.LogVerbosity).To(Equal(oldAutoscaler.LogVerbosity))
				Expect(autoscaler.BalancingIgnoredLabels).To(Equal(oldAutoscaler.BalancingIgnoredLabels))
				Expect(autoscaler.MaxNodeProvisionTime).To(Equal(oldAutoscaler.MaxNodeProvisionTime))
				Expect(autoscaler.MaxPodGracePeriod).To(Equal(oldAutoscaler.MaxPodGracePeriod))
				Expect(autoscaler.PodPriorityThresold).To(Equal(oldAutoscaler.PodPriorityThresold))
				Expect(autoscaler.ResourcesLimits.Memory.Min).To(Equal(oldAutoscaler.ResourcesLimits.Memory.Min))
				Expect(autoscaler.ResourcesLimits.Memory.Max).To(Equal(oldAutoscaler.ResourcesLimits.Memory.Max))
				Expect(autoscaler.ResourcesLimits.MaxNodesTotal).To(Equal(oldAutoscaler.ResourcesLimits.MaxNodesTotal))
				Expect(autoscaler.ScaleDown.DelayAfterDelete).To(Equal(oldAutoscaler.ScaleDown.DelayAfterDelete))
				Expect(autoscaler.ScaleDown.DelayAfterFailure).To(Equal(oldAutoscaler.ScaleDown.DelayAfterFailure))
				Expect(autoscaler.ScaleDown.Enabled).To(Equal(oldAutoscaler.ScaleDown.Enabled))
				Expect(autoscaler.ScaleDown.UnneededTime).To(Equal(oldAutoscaler.ScaleDown.UnneededTime))
				Expect(autoscaler.ScaleDown.UtilizationThreshold).To(Equal(oldAutoscaler.ScaleDown.UtilizationThreshold))

				By("Delete the autoscaler of the cluster")
				resp, err = rosaClient.AutoScaler.DeleteAutoScaler(clusterID)
				Expect(err).ToNot(HaveOccurred())
				textData = rosaClient.Parser.TextData.Input(resp).Parse().Tip()
				Expect(textData).
					To(ContainSubstring(
						"INFO: Successfully deleted autoscaler configuration for cluster '%s'",
						clusterID))
			})
	})

	Describe("validation testing", func() {

		Context("create/describe/edit/delete autoscaler - [id:67348]",
			labels.Medium, labels.Runtime.Day2, labels.FedRAMP,
			func() {

				It("for hcp cluster",
					func() {
						if !hostedCluster {
							SkipNotHosted()
						}

						By("Create the autoscaler to the cluster")
						resp, err := rosaClient.AutoScaler.CreateAutoScaler(clusterID, "--balance-similar-node-groups",
							"--skip-nodes-with-local-storage",
							"--log-verbosity", "4",
							"--max-pod-grace-period", "0",
							"--pod-priority-threshold", "1",
							"--ignore-daemonsets-utilization",
							"--max-node-provision-time", "10m",
							"--balancing-ignored-labels", "aaa",
							"--max-nodes-total", "1000",
							"--min-cores", "0",
							"--scale-down-delay-after-add", "10s",
							"--max-cores", "100",
							"--min-memory", "0",
							"--max-memory", "4096",
							"--scale-down-enabled",
							"--scale-down-utilization-threshold", "0.5",
							"--scale-down-delay-after-delete", "10s",
							"--scale-down-delay-after-failure", "10s",
							"--gpu-limit", "nvidia.com/gpu,0,10",
							"--gpu-limit", "amd.com/gpu,1,5",
							"--scale-down-unneeded-time", "10s")
						Expect(err).To(HaveOccurred())
						textData := rosaClient.Parser.TextData.Input(resp).Parse().Tip()
						Expect(textData).
							To(
								ContainSubstring(
									"ERR: Hosted Control Plane clusters do not support cluster-autoscaler configuration"))

						By("Describe the autoscaler of the cluster")
						_, err = rosaClient.AutoScaler.DescribeAutoScaler(clusterID)
						Expect(err).NotTo(HaveOccurred())

						By("Edit the autoscaler of the cluster")
						resp, err = rosaClient.AutoScaler.EditAutoScaler(clusterID, "--ignore-daemonsets-utilization",
							"--min-cores", "0",
							"--max-cores", "10",
							"--scale-down-delay-after-add", "0s",
							"--gpu-limit", "amd.com/gpu,1,5")
						Expect(err).To(HaveOccurred())
						textData = rosaClient.Parser.TextData.Input(resp).Parse().Tip()
						Expect(textData).To(ContainSubstring("Unable to use flag"))
						Expect(textData).To(ContainSubstring("when editing a Hosted Control Plane cluster autoscaler"))

						// DELETE on an HCP cluster used to be rejected outright. Phase-2 repurposes it as
						// a reset to default values instead, see the "autoscaler testing on hosted-cp
						// cluster" block for that coverage.
					})

				It("for classic non-autoscaler cluster",
					func() {
						if hostedCluster {
							SkipNotClassic()
						}

						if clusterConfig.Autoscaler != nil {
							Skip("autoscaler should not be enabled for 67348")
						}

						By("Describe autoscaler when no autoscaler exists in cluster")
						output, err := rosaClient.AutoScaler.DescribeAutoScaler(clusterID)
						Expect(err).To(HaveOccurred())
						textData := rosaClient.Parser.TextData.Input(output).Parse().Tip()
						Expect(textData).
							To(
								ContainSubstring("ERR: No autoscaler exists for cluster '%s'", clusterID))

						By("Edit autoscaler when no autoscaler exists in cluster")
						resp, err := rosaClient.AutoScaler.EditAutoScaler(clusterID, "--ignore-daemonsets-utilization",
							"--min-cores", "0",
							"--max-cores", "10",
							"--scale-down-delay-after-add", "0s",
							"--gpu-limit", "amd.com/gpu,1,5")
						Expect(err).To(HaveOccurred())
						textData = rosaClient.Parser.TextData.Input(resp).Parse().Tip()
						Expect(textData).
							To(
								ContainSubstring(
									"ERR: No autoscaler for cluster '%s' has been found", clusterID))

						resp, err = rosaClient.AutoScaler.EditAutoScaler(clusterID)
						Expect(err).To(HaveOccurred())
						textData = rosaClient.Parser.TextData.Input(resp).Parse().Tip()
						Expect(textData).
							To(
								ContainSubstring(
									"ERR: No autoscaler for cluster '%s' has been found", clusterID))

						By("Delete autoscaler when no autoscaler exists in cluster")
						resp, err = rosaClient.AutoScaler.DeleteAutoScaler(clusterID)
						Expect(err).To(HaveOccurred())
						textData = rosaClient.Parser.TextData.Input(resp).Parse().Tip()
						Expect(textData).
							To(ContainSubstring("ERR: failed to delete autoscaler configuration for cluster '%s", clusterID))
						Expect(textData).
							To(ContainSubstring("Autoscaler for cluster ID '%s' is not found", clusterID))

						By("Create autoscaler without setting cluster id")
						resp, err = rosaClient.AutoScaler.CreateAutoScaler("")
						Expect(err).To(HaveOccurred())
						textData = rosaClient.Parser.TextData.Input(resp).Parse().Tip()
						Expect(textData).To(ContainSubstring("Error: required flag(s) \"cluster\" not set"))

						By("Create the autoscaler with invalid value set one at a time")

						errAndFlagCreateMap := map[string][]string{
							"Error: unknown flag: --invalid": {"--invalid", "invalid"},
							"Error: invalid argument \"ty\" for \"--balance-similar-node-groups\" " +
								"flag: must be true or false": {"--balance-similar-node-groups=ty"},
							"Error: invalid argument \"ty\" for \"--skip-nodes-with-local-storage\" flag" +
								": must be true or false": {"--skip-nodes-with-local-storage=ty"},
							fmt.Sprintf("ERR: Failed creating autoscaler configuration for cluster '%s'"+
								": error validating log-verbosity: "+
								"number must be greater or "+
								"equal to zero", clusterID): {"--log-verbosity", "-1"},
							fmt.Sprintf("ERR: Failed creating autoscaler configuration for cluster '%s'"+
								": error validating max-pod-grace-period: "+
								"number must be greater or equal to zero",
								clusterID): {"--max-pod-grace-period", "-1"},
							"Error: invalid argument \"ss\" for \"--pod-priority-threshold\" " +
								"flag: must be an integer": {"--pod-priority-threshold", "ss"},
							"Error: invalid argument \"ty\" for \"--ignore-daemonsets-utilization\" " +
								"flag: must be true or false": {"--ignore-daemonsets-utilization=ty"},
							fmt.Sprintf("ERR: Failed creating autoscaler configuration for cluster '%s': "+
								"time: unknown unit \"-\" in duration \"9-\"",
								clusterID): {"--max-node-provision-time", "9-"},
							fmt.Sprintf("ERR: Failed creating autoscaler configuration for cluster '%s': "+
								"error validating max-nodes-total: "+
								"number must be greater or equal to zero",
								clusterID): {"--max-nodes-total", "-1"},
							"Error: if any flags in the group [min-cores max-cores] " +
								"are set they must all be set; " +
								"missing [max-cores]": {"--min-cores", "1"},
							"Error: if any flags in the group [min-cores max-cores] " +
								"are set they must all be set; " +
								"missing [min-cores]": {"--max-cores", "1"},
							fmt.Sprintf("ERR: Failed creating autoscaler configuration for cluster '%s': "+
								"error validating min-cores: number must be greater or equal to zero",
								clusterID): {"--min-cores", "-1", "--max-cores", "1"},
							fmt.Sprintf("ERR: Failed creating autoscaler configuration for cluster '%s': "+
								"error validating max-cores: number must be greater or equal to zero",
								clusterID): {"--min-cores", "1", "--max-cores", "-1"},
							fmt.Sprintf("ERR: Failed creating autoscaler configuration for cluster '%s': "+
								"error validating cores range: max value must be greater or equal than min value 10",
								clusterID): {"--min-cores", "10", "--max-cores", "8"},
							"Error: if any flags in the group [min-memory max-memory] " +
								"are set they must all be set; " +
								"missing [max-memory]": {"--min-memory", "1"},
							"Error: if any flags in the group [min-memory max-memory] " +
								"are set they must all be set; " +
								"missing [min-memory]": {"--max-memory", "1"},
							fmt.Sprintf("ERR: Failed creating autoscaler configuration for cluster '%s': "+
								"error validating min-memory: number must be greater or equal to zero",
								clusterID): {"--min-memory", "-1", "--max-memory", "1"},
							fmt.Sprintf("ERR: Failed creating autoscaler configuration for cluster '%s': "+
								"error validating max-memory: number must be greater or equal to zero",
								clusterID): {"--min-memory", "1", "--max-memory", "-1"},
							fmt.Sprintf("ERR: Failed creating autoscaler configuration for cluster '%s': "+
								"error validating memory range: max value must be greater or equal than min value 10",
								clusterID): {"--min-memory", "10", "--max-memory", "8"},
							"Error: invalid argument \"ty\" for \"--scale-down-enabled\" flag: " +
								"must be true or false": {"--scale-down-enabled=ty"},
							fmt.Sprintf("ERR: Failed creating autoscaler configuration for cluster '%s': "+
								"error validating delay-after-add: time: "+
								"unknown unit \"-\" in duration \"20-\"",
								clusterID): {"--scale-down-delay-after-add", "20-"},
							"Error: invalid argument \"ss\" for \"--scale-down-utilization-threshold\" " +
								"flag: must be a number": {"--scale-down-utilization-threshold", "ss"},
							fmt.Sprintf("ERR: Failed creating autoscaler configuration for cluster '%s': "+
								"error validating utilization-threshold: "+
								"expecting a floating-point number greater than 0 and less than 1, got -1",
								clusterID): {"--scale-down-utilization-threshold", "-1"},
							fmt.Sprintf("ERR: Failed creating autoscaler configuration for cluster '%s': "+
								"error validating utilization-threshold: "+
								"expecting a floating-point number greater than 0 and less than 1, got 0",
								clusterID): {"--scale-down-utilization-threshold", "0"},
							fmt.Sprintf("ERR: Failed creating autoscaler configuration for cluster '%s': "+
								"error validating utilization-threshold: "+
								"expecting a floating-point number greater than 0 and less than 1, got 1",
								clusterID): {"--scale-down-utilization-threshold", "1"},
							fmt.Sprintf("ERR: Failed creating autoscaler configuration for cluster '%s': "+
								"error validating utilization-threshold: "+
								"expecting a floating-point number greater than 0 and less than 1, got 2",
								clusterID): {"--scale-down-utilization-threshold", "2"},
							fmt.Sprintf("ERR: Failed creating autoscaler configuration for cluster '%s': "+
								"error validating delay-after-delete: time: "+
								"unknown unit \"-\" in duration \"20-\"",
								clusterID): {"--scale-down-delay-after-delete", "20-"},
							fmt.Sprintf("ERR: Failed creating autoscaler configuration for cluster '%s': "+
								"error validating delay-after-failure: time: "+
								"unknown unit \"-\" in duration \"20-\"",
								clusterID): {"--scale-down-delay-after-failure", "20-"},
							fmt.Sprintf("ERR: Failed creating autoscaler configuration for cluster '%s': "+
								"error validating unneeded-time: time: "+
								"unknown unit \"-\" in duration \"20-\"",
								clusterID): {"--scale-down-unneeded-time", "20-"},
							fmt.Sprintf("ERR: Failed creating autoscaler configuration for cluster '%s': "+
								"error validating GPU range: "+
								"max value must be greater or equal than min value 10",
								clusterID): {"--gpu-limit", "nvidia.com/gpu,10,0"},
							fmt.Sprintf("ERR: Failed creating autoscaler configuration for cluster '%s': "+
								"error validating GPU range: "+
								"max value must be greater or equal than min value 5",
								clusterID): {"--gpu-limit", "amd.com/gpu,5,1"},
							"Error: invalid argument \"100000000000000000000000\" for " +
								"\"--max-cores\" flag: " +
								"must be an integer": {"--min-cores", "5", "--max-cores", "100000000000000000000000"},
							"Error: invalid argument \"100000000000000000000000\" for " +
								"\"--max-memory\" flag: must be an integer": {"--min-memory", "5", "--max-memory", "100000000000000000000000"},
						}

						for errMsg, flag := range errAndFlagCreateMap {
							resp, err = rosaClient.AutoScaler.CreateAutoScaler(clusterID, flag...)
							Expect(err).To(HaveOccurred())
							textData = rosaClient.Parser.TextData.Input(resp).Parse().Tip()
							Expect(textData).To(ContainSubstring(errMsg))
						}

						By("Create the autoscaler to the cluster")
						resp, err = rosaClient.AutoScaler.CreateAutoScaler(clusterID, "--balance-similar-node-groups",
							"--skip-nodes-with-local-storage",
							"--log-verbosity", "4",
							"--max-pod-grace-period", "0",
							"--pod-priority-threshold", "1",
							"--ignore-daemonsets-utilization",
							"--max-node-provision-time", "10m",
							"--balancing-ignored-labels", "aaa",
							"--max-nodes-total", "100",
							"--min-cores", "0",
							"--scale-down-delay-after-add", "10s",
							"--max-cores", "100",
							"--min-memory", "0",
							"--max-memory", "4096",
							"--scale-down-enabled",
							"--scale-down-utilization-threshold", "0.5",
							"--scale-down-delay-after-delete", "10s",
							"--scale-down-delay-after-failure", "10s",
							"--gpu-limit", "nvidia.com/gpu,0,10",
							"--gpu-limit", "amd.com/gpu,1,5",
							"--scale-down-unneeded-time", "10s")
						Expect(err).ToNot(HaveOccurred())
						textData = rosaClient.Parser.TextData.Input(resp).Parse().Tip()
						Expect(textData).
							To(
								ContainSubstring(
									"INFO: Successfully created autoscaler configuration for cluster '%s'",
									clusterID))

						defer func() {
							By("Delete the autoscaler of the cluster")
							resp, err = rosaClient.AutoScaler.DeleteAutoScaler(clusterID)
							Expect(err).ToNot(HaveOccurred())
						}()

						By("Edit autoscaler without setting cluster id")
						resp, err = rosaClient.AutoScaler.EditAutoScaler("")
						Expect(err).To(HaveOccurred())
						textData = rosaClient.Parser.TextData.Input(resp).Parse().Tip()
						Expect(textData).To(ContainSubstring("Error: required flag(s) \"cluster\" not set"))

						By("Edit the autoscaler with invalid value set one at a time")

						errAndFlagEditMap := map[string][]string{
							"Error: unknown flag: --invalid": {"--invalid", "invalid"},
							"Error: invalid argument \"ty\" for \"--balance-similar-node-groups\" " +
								"flag: must be true or false": {"--balance-similar-node-groups=ty"},
							"Error: invalid argument \"ty\" for \"--skip-nodes-with-local-storage\" flag" +
								": must be true or false": {"--skip-nodes-with-local-storage=ty"},
							fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s'"+
								": error validating log-verbosity: "+
								"number must be greater or "+
								"equal to zero", clusterID): {"--log-verbosity", "-1"},
							fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s'"+
								": error validating max-pod-grace-period: "+
								"number must be greater or equal to zero",
								clusterID): {"--max-pod-grace-period", "-1"},
							"Error: invalid argument \"ss\" for \"--pod-priority-threshold\" " +
								"flag: must be an integer": {"--pod-priority-threshold", "ss"},
							"Error: invalid argument \"ty\" for \"--ignore-daemonsets-utilization\" " +
								"flag: must be true or false": {"--ignore-daemonsets-utilization=ty"},
							fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
								"time: unknown unit \"-\" in duration \"9-\"",
								clusterID): {"--max-node-provision-time", "9-"},
							fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
								"error validating max-nodes-total: "+
								"number must be greater or equal to zero",
								clusterID): {"--max-nodes-total", "-1"},
							"Error: if any flags in the group [min-cores max-cores] " +
								"are set they must all be set; " +
								"missing [max-cores]": {"--min-cores", "1"},
							"Error: if any flags in the group [min-cores max-cores] " +
								"are set they must all be set; " +
								"missing [min-cores]": {"--max-cores", "1"},
							fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
								"error validating min-cores: number must be greater or equal to zero",
								clusterID): {"--min-cores", "-1", "--max-cores", "1"},
							fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
								"error validating max-cores: number must be greater or equal to zero",
								clusterID): {"--min-cores", "1", "--max-cores", "-1"},
							fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
								"error validating cores range: max value must be greater or equal than min value 10",
								clusterID): {"--min-cores", "10", "--max-cores", "8"},
							"Error: if any flags in the group [min-memory max-memory] " +
								"are set they must all be set; " +
								"missing [max-memory]": {"--min-memory", "1"},
							"Error: if any flags in the group [min-memory max-memory] " +
								"are set they must all be set; " +
								"missing [min-memory]": {"--max-memory", "1"},
							fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
								"error validating min-memory: number must be greater or equal to zero",
								clusterID): {"--min-memory", "-1", "--max-memory", "1"},
							fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
								"error validating max-memory: number must be greater or equal to zero",
								clusterID): {"--min-memory", "1", "--max-memory", "-1"},
							fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
								"error validating memory range: max value must be greater or equal than min value 10",
								clusterID): {"--min-memory", "10", "--max-memory", "8"},
							"Error: invalid argument \"ty\" for \"--scale-down-enabled\" flag: " +
								"must be true or false": {"--scale-down-enabled=ty"},
							fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
								"error validating delay-after-add: time: "+
								"unknown unit \"-\" in duration \"20-\"",
								clusterID): {"--scale-down-delay-after-add", "20-"},
							"Error: invalid argument \"ss\" for \"--scale-down-utilization-threshold\" " +
								"flag: must be a number": {"--scale-down-utilization-threshold", "ss"},
							fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
								"error validating utilization-threshold: "+
								"expecting a floating-point number greater than 0 and less than 1, got -1",
								clusterID): {"--scale-down-utilization-threshold", "-1"},
							fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
								"error validating utilization-threshold: "+
								"expecting a floating-point number greater than 0 and less than 1, got 0",
								clusterID): {"--scale-down-utilization-threshold", "0"},
							fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
								"error validating utilization-threshold: "+
								"expecting a floating-point number greater than 0 and less than 1, got 1",
								clusterID): {"--scale-down-utilization-threshold", "1"},
							fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
								"error validating utilization-threshold: "+
								"expecting a floating-point number greater than 0 and less than 1, got 2",
								clusterID): {"--scale-down-utilization-threshold", "2"},
							fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
								"error validating delay-after-delete: time: "+
								"unknown unit \"-\" in duration \"20-\"",
								clusterID): {"--scale-down-delay-after-delete", "20-"},
							fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
								"error validating delay-after-failure: time: "+
								"unknown unit \"-\" in duration \"20-\"",
								clusterID): {"--scale-down-delay-after-failure", "20-"},
							fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
								"error validating unneeded-time: time: "+
								"unknown unit \"-\" in duration \"20-\"",
								clusterID): {"--scale-down-unneeded-time", "20-"},
							fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
								"error validating GPU range: "+
								"max value must be greater or equal than min value 10",
								clusterID): {"--gpu-limit", "nvidia.com/gpu,10,0"},
							fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
								"error validating GPU range: "+
								"max value must be greater or equal than min value 5",
								clusterID): {"--gpu-limit", "amd.com/gpu,5,1"},
							"Error: invalid argument \"100000000000000000000000\" for " +
								"\"--max-cores\" flag: " +
								"must be an integer": {"--min-cores", "5", "--max-cores", "100000000000000000000000"},
							"Error: invalid argument \"100000000000000000000000\" for " +
								"\"--max-memory\" flag: must be an integer": {"--min-memory", "5", "--max-memory", "100000000000000000000000"},
						}

						for errMsg, flag := range errAndFlagEditMap {
							resp, err = rosaClient.AutoScaler.EditAutoScaler(clusterID, flag...)
							Expect(err).To(HaveOccurred())
							textData = rosaClient.Parser.TextData.Input(resp).Parse().Tip()
							Expect(textData).To(ContainSubstring(errMsg))
						}
					})
			})

		It("create/describe/edit/delete autoscaler for autoscaler enabled cluster - [id:74468]",
			labels.Medium, labels.Runtime.Day1Post, labels.FedRAMP,
			func() {
				if hostedCluster {
					SkipNotClassic()
				}

				if clusterConfig.Autoscaler == nil {
					SkipTestOnFeature("autoscaler")
				}

				By("Create the autoscaler to the cluster when already existing")
				resp, err := rosaClient.AutoScaler.CreateAutoScaler(clusterID, "--balance-similar-node-groups",
					"--skip-nodes-with-local-storage",
					"--log-verbosity", "4",
					"--max-pod-grace-period", "0",
					"--pod-priority-threshold", "1",
					"--ignore-daemonsets-utilization",
					"--max-node-provision-time", "10m",
					"--balancing-ignored-labels", "aaa",
					"--max-nodes-total", "1000",
					"--min-cores", "0",
					"--scale-down-delay-after-add", "10s",
					"--max-cores", "100",
					"--min-memory", "0",
					"--max-memory", "4096",
					"--scale-down-enabled",
					"--scale-down-utilization-threshold", "0.5",
					"--scale-down-delay-after-delete", "10s",
					"--scale-down-delay-after-failure", "10s",
					"--gpu-limit", "nvidia.com/gpu,0,10",
					"--gpu-limit", "amd.com/gpu,1,5",
					"--scale-down-unneeded-time", "10s")
				Expect(err).To(HaveOccurred())
				textData := rosaClient.Parser.TextData.Input(resp).Parse().Tip()
				Expect(textData).
					To(
						ContainSubstring(
							"ERR: Autoscaler for cluster '%s' already exists", clusterID))

				By("Edit autoscaler without setting cluster id")
				resp, err = rosaClient.AutoScaler.EditAutoScaler("")
				Expect(err).To(HaveOccurred())
				textData = rosaClient.Parser.TextData.Input(resp).Parse().Tip()
				Expect(textData).
					To(
						ContainSubstring("Error: required flag(s) \"cluster\" not set"))

				By("Edit the autoscaler with invalid value set one at a time")

				errAndFlagEditMap := map[string][]string{
					"Error: unknown flag: --invalid": {"--invalid", "invalid"},
					"Error: invalid argument \"ty\" for \"--balance-similar-node-groups\" " +
						"flag: must be true or false": {"--balance-similar-node-groups=ty"},
					"Error: invalid argument \"ty\" for \"--skip-nodes-with-local-storage\" flag" +
						": must be true or false": {"--skip-nodes-with-local-storage=ty"},
					fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s'"+
						": error validating log-verbosity: "+
						"number must be greater or "+
						"equal to zero", clusterID): {"--log-verbosity", "-1"},
					fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s'"+
						": error validating max-pod-grace-period: "+
						"number must be greater or equal to zero",
						clusterID): {"--max-pod-grace-period", "-1"},
					"Error: invalid argument \"ss\" for \"--pod-priority-threshold\" " +
						"flag: must be an integer": {"--pod-priority-threshold", "ss"},
					"Error: invalid argument \"ty\" for \"--ignore-daemonsets-utilization\" " +
						"flag: must be true or false": {"--ignore-daemonsets-utilization=ty"},
					fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
						"time: unknown unit \"-\" in duration \"9-\"",
						clusterID): {"--max-node-provision-time", "9-"},
					fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
						"error validating max-nodes-total: "+
						"number must be greater or equal to zero",
						clusterID): {"--max-nodes-total", "-1"},
					"Error: if any flags in the group [min-cores max-cores] " +
						"are set they must all be set; " +
						"missing [max-cores]": {"--min-cores", "1"},
					"Error: if any flags in the group [min-cores max-cores] " +
						"are set they must all be set; " +
						"missing [min-cores]": {"--max-cores", "1"},
					fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
						"error validating min-cores: number must be greater or equal to zero",
						clusterID): {"--min-cores", "-1", "--max-cores", "1"},
					fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
						"error validating max-cores: number must be greater or equal to zero",
						clusterID): {"--min-cores", "1", "--max-cores", "-1"},
					fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
						"error validating cores range: max value must be greater or equal than min value 10",
						clusterID): {"--min-cores", "10", "--max-cores", "8"},
					"Error: if any flags in the group [min-memory max-memory] " +
						"are set they must all be set; " +
						"missing [max-memory]": {"--min-memory", "1"},
					"Error: if any flags in the group [min-memory max-memory] " +
						"are set they must all be set; " +
						"missing [min-memory]": {"--max-memory", "1"},
					fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
						"error validating min-memory: number must be greater or equal to zero",
						clusterID): {"--min-memory", "-1", "--max-memory", "1"},
					fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
						"error validating max-memory: number must be greater or equal to zero",
						clusterID): {"--min-memory", "1", "--max-memory", "-1"},
					fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
						"error validating memory range: max value must be greater or equal than min value 10",
						clusterID): {"--min-memory", "10", "--max-memory", "8"},
					"Error: invalid argument \"ty\" for \"--scale-down-enabled\" flag: " +
						"must be true or false": {"--scale-down-enabled=ty"},
					fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
						"error validating delay-after-add: time: "+
						"unknown unit \"-\" in duration \"20-\"",
						clusterID): {"--scale-down-delay-after-add", "20-"},
					"Error: invalid argument \"ss\" for \"--scale-down-utilization-threshold\" " +
						"flag: must be a number": {"--scale-down-utilization-threshold", "ss"},
					fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
						"error validating utilization-threshold: "+
						"expecting a floating-point number greater than 0 and less than 1, got -1",
						clusterID): {"--scale-down-utilization-threshold", "-1"},
					fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
						"error validating utilization-threshold: "+
						"expecting a floating-point number greater than 0 and less than 1, got 0",
						clusterID): {"--scale-down-utilization-threshold", "0"},
					fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
						"error validating utilization-threshold: "+
						"expecting a floating-point number greater than 0 and less than 1, got 1",
						clusterID): {"--scale-down-utilization-threshold", "1"},
					fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
						"error validating utilization-threshold: "+
						"expecting a floating-point number greater than 0 and less than 1, got 2",
						clusterID): {"--scale-down-utilization-threshold", "2"},
					fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
						"error validating delay-after-delete: time: "+
						"unknown unit \"-\" in duration \"20-\"",
						clusterID): {"--scale-down-delay-after-delete", "20-"},
					fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
						"error validating delay-after-failure: time: "+
						"unknown unit \"-\" in duration \"20-\"",
						clusterID): {"--scale-down-delay-after-failure", "20-"},
					fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
						"error validating unneeded-time: time: "+
						"unknown unit \"-\" in duration \"20-\"",
						clusterID): {"--scale-down-unneeded-time", "20-"},
					fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
						"error validating GPU range: "+
						"max value must be greater or equal than min value 10",
						clusterID): {"--gpu-limit", "nvidia.com/gpu,10,0"},
					fmt.Sprintf("ERR: Failed updating autoscaler configuration for cluster '%s': "+
						"error validating GPU range: "+
						"max value must be greater or equal than min value 5",
						clusterID): {"--gpu-limit", "amd.com/gpu,5,1"},
					"Error: invalid argument \"100000000000000000000000\" for " +
						"\"--max-cores\" flag: " +
						"must be an integer": {"--min-cores", "5", "--max-cores", "100000000000000000000000"},
					"Error: invalid argument \"100000000000000000000000\" for " +
						"\"--max-memory\" flag: must be an integer": {"--min-memory", "5", "--max-memory", "100000000000000000000000"},
				}

				for errMsg, flag := range errAndFlagEditMap {
					resp, err = rosaClient.AutoScaler.EditAutoScaler(clusterID, flag...)
					Expect(err).To(HaveOccurred())
					textData = rosaClient.Parser.TextData.Input(resp).Parse().Tip()
					Expect(textData).To(ContainSubstring(errMsg))
				}
			})
	})
})
