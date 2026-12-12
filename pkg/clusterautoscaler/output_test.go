// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package clusterautoscaler

import (
	"fmt"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	cmv1 "github.com/openshift-online/ocm-sdk-go/clustersmgmt/v1"

	"github.com/openshift/rosa/pkg/test"
)

var optionalFieldOutput = `
Balance Similar Node Groups:               No
Skip Nodes With Local Storage:             Yes
Log Verbosity:                             2
Labels Ignored For Node Balancing:         foo, bar
Ignore DaemonSets Utilization:             Yes
Maximum Node Provision Time:               10m
Maximum Pod Grace Period:                  10
Pod Priority Threshold:                    10
Resource Limits:
 - Maximum Nodes:                          10
 - Minimum Number of Cores:                20
 - Maximum Number of Cores:                30
 - Minimum Memory (GiB):                   5
 - Maximum Memory (GiB):                   10
 - GPU Limitations:
  - Type: nvidia.com/gpu
   - Min:  10
   - Max:  20
Scale Down:
 - Enabled:                                Yes
 - Node Unneeded Time:                     25m
 - Node Utilization Threshold:             20
 - Delay After Node Added:                 5m
 - Delay After Node Deleted:               20m
 - Delay After Node Deletion Failure:      10m
`

var mandatoryFieldOutput = `
Balance Similar Node Groups:               No
Skip Nodes With Local Storage:             Yes
Log Verbosity:                             2
Ignore DaemonSets Utilization:             Yes
Maximum Pod Grace Period:                  10
Pod Priority Threshold:                    10
Resource Limits:
 - Maximum Nodes:                          10
 - Minimum Number of Cores:                20
 - Maximum Number of Cores:                30
 - Minimum Memory (GiB):                   5
 - Maximum Memory (GiB):                   10
Scale Down:
 - Enabled:                                Yes
 - Node Utilization Threshold:             20
`

var _ = Describe("Print Autoscaler", func() {

	It("Correctly prints with optional fields set", func() {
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
			sd.UtilizationThreshold("20")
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

		out := PrintAutoscaler(autoscaler)
		Expect(out).NotTo(BeNil())
		Expect(optionalFieldOutput).To(Equal(out))
	})

	It("Correctly sprints with mandatory fields", func() {
		autoscaler := test.MockAutoscaler(func(a *cmv1.ClusterAutoscalerBuilder) {
			a.PodPriorityThreshold(10)
			a.LogVerbosity(2)
			a.MaxPodGracePeriod(10)
			a.IgnoreDaemonsetsUtilization(true)
			a.SkipNodesWithLocalStorage(true)
			a.BalanceSimilarNodeGroups(false)

			sd := &cmv1.AutoscalerScaleDownConfigBuilder{}
			sd.Enabled(true)
			sd.UtilizationThreshold("20")
			a.ScaleDown(sd)

			rl := &cmv1.AutoscalerResourceLimitsBuilder{}
			rl.MaxNodesTotal(10)

			mem := &cmv1.ResourceRangeBuilder{}
			mem.Max(10).Min(5)
			rl.Memory(mem)

			cores := &cmv1.ResourceRangeBuilder{}
			cores.Min(20).Max(30)
			rl.Cores(cores)
			a.ResourceLimits(rl)
		})

		out := PrintAutoscaler(autoscaler)
		fmt.Println(out)
		Expect(out).NotTo(BeNil())
		Expect(mandatoryFieldOutput).To(Equal(out))
	})
})

var hostedCpPhase1OnlyOutput = `
Maximum Node Provision Time:               15m
Maximum Pod Grace Period:                  600
Pod Priority Threshold:                    -10
Resource Limits:
 - Maximum Nodes:                          100
`

var hostedCpAllValuesOutput = `
Maximum Node Provision Time:               15m
Maximum Pod Grace Period:                  600
Pod Priority Threshold:                    -10
Resource Limits:
 - Maximum Nodes:                          100
Scale Down:
 - Enabled:                                Yes
 - Node Unneeded Time:                     10m
 - Node Utilization Threshold:             0.5
 - Delay After Node Added:                 10m
 - Delay After Node Deleted:               0s
 - Delay After Node Deletion Failure:      3m
Labels Ignored For Node Balancing:         custom.label/zone
Expanders:                                 Priority, LeastWaste
Max Free Difference Ratio:                 0.1
Kube Client QPS:                           200
Kube Client Burst:                         300
`

var hostedCpScaleDownDisabledOutput = `
Maximum Node Provision Time:               15m
Maximum Pod Grace Period:                  600
Pod Priority Threshold:                    -10
Resource Limits:
 - Maximum Nodes:                          100
Scale Down:
 - Enabled:                                No
`

var hostedCpZeroQPSOutput = `
Maximum Node Provision Time:               15m
Maximum Pod Grace Period:                  600
Pod Priority Threshold:                    -10
Resource Limits:
 - Maximum Nodes:                          100
Kube Client QPS:                           0
`

var _ = Describe("Print Hypershift Autoscaler", func() {

	It("Prints only Phase-1 fields when no Phase-2 value has been returned", func() {
		autoscaler := test.MockAutoscaler(func(a *cmv1.ClusterAutoscalerBuilder) {
			a.MaxNodeProvisionTime("15m")
			a.MaxPodGracePeriod(600)
			a.PodPriorityThreshold(-10)

			rl := &cmv1.AutoscalerResourceLimitsBuilder{}
			rl.MaxNodesTotal(100)
			a.ResourceLimits(rl)
		})

		out := PrintHypershiftAutoscaler(autoscaler)
		Expect(out).To(Equal(hostedCpPhase1OnlyOutput))
	})

	It("Prints every Phase-2 field when all are set", func() {
		autoscaler := test.MockAutoscaler(func(a *cmv1.ClusterAutoscalerBuilder) {
			a.MaxNodeProvisionTime("15m")
			a.MaxPodGracePeriod(600)
			a.PodPriorityThreshold(-10)

			rl := &cmv1.AutoscalerResourceLimitsBuilder{}
			rl.MaxNodesTotal(100)
			a.ResourceLimits(rl)

			sd := &cmv1.AutoscalerScaleDownConfigBuilder{}
			sd.Enabled(true)
			sd.UnneededTime("10m")
			sd.UtilizationThreshold("0.5")
			sd.DelayAfterAdd("10m")
			sd.DelayAfterDelete("0s")
			sd.DelayAfterFailure("3m")
			a.ScaleDown(sd)

			a.BalancingIgnoredLabels("custom.label/zone")
			a.Expanders("Priority", "LeastWaste")
			a.MaxFreeDifferenceRatio("0.1")
			a.KubeClientQPS(200)
			a.KubeClientBurst(300)
		})

		out := PrintHypershiftAutoscaler(autoscaler)
		Expect(out).To(Equal(hostedCpAllValuesOutput))
	})

	It("Shows only Enabled: No when scale-down is disabled", func() {
		autoscaler := test.MockAutoscaler(func(a *cmv1.ClusterAutoscalerBuilder) {
			a.MaxNodeProvisionTime("15m")
			a.MaxPodGracePeriod(600)
			a.PodPriorityThreshold(-10)

			rl := &cmv1.AutoscalerResourceLimitsBuilder{}
			rl.MaxNodesTotal(100)
			a.ResourceLimits(rl)

			sd := &cmv1.AutoscalerScaleDownConfigBuilder{}
			sd.Enabled(false)
			a.ScaleDown(sd)
		})

		out := PrintHypershiftAutoscaler(autoscaler)
		Expect(out).To(Equal(hostedCpScaleDownDisabledOutput))
	})

	It("Omits the Enabled row when scale_down is present but enabled is absent", func() {
		autoscaler := test.MockAutoscaler(func(a *cmv1.ClusterAutoscalerBuilder) {
			a.MaxNodeProvisionTime("15m")
			a.MaxPodGracePeriod(600)
			a.PodPriorityThreshold(-10)

			rl := &cmv1.AutoscalerResourceLimitsBuilder{}
			rl.MaxNodesTotal(100)
			a.ResourceLimits(rl)

			// The OCM schema marks no AutoscalerScaleDownConfig field as required, so a response can
			// carry unneeded_time without enabled. Printing "No" here would misreport an absent value
			// as explicitly disabled.
			sd := &cmv1.AutoscalerScaleDownConfigBuilder{}
			sd.UnneededTime("10m")
			a.ScaleDown(sd)
		})

		out := PrintHypershiftAutoscaler(autoscaler)
		Expect(out).NotTo(ContainSubstring("Enabled:"))
		Expect(out).To(ContainSubstring("Node Unneeded Time:"))
	})

	It("Prints kube_client_qps 0 as a configured value, not an absent one", func() {
		autoscaler := test.MockAutoscaler(func(a *cmv1.ClusterAutoscalerBuilder) {
			a.MaxNodeProvisionTime("15m")
			a.MaxPodGracePeriod(600)
			a.PodPriorityThreshold(-10)

			rl := &cmv1.AutoscalerResourceLimitsBuilder{}
			rl.MaxNodesTotal(100)
			a.ResourceLimits(rl)

			a.KubeClientQPS(0)
		})

		out := PrintHypershiftAutoscaler(autoscaler)
		Expect(out).To(Equal(hostedCpZeroQPSOutput))
	})
})
