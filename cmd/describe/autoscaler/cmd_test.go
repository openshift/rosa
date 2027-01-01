// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package autoscaler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	cmv1 "github.com/openshift-online/ocm-sdk-go/clustersmgmt/v1"
	. "github.com/openshift-online/ocm-sdk-go/testing"
	"github.com/spf13/cobra"

	"github.com/openshift/rosa/pkg/output"
	"github.com/openshift/rosa/pkg/rosa"
	. "github.com/openshift/rosa/pkg/test"
	"github.com/openshift/rosa/tests/utils/helper"
)

func TestDescribeAutoscaler(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "rosa describe autoscaler")
}

var _ = Describe("rosa describe autoscaler", func() {
	Context("Create Command", func() {
		It("Returns Command", func() {

			cmd := NewDescribeAutoscalerCommand()
			Expect(cmd).NotTo(BeNil())

			Expect(cmd.Use).To(Equal(use))
			Expect(cmd.Example).To(Equal(example))
			Expect(cmd.Short).To(Equal(short))
			Expect(cmd.Long).To(Equal(long))
			Expect(cmd.Args).NotTo(BeNil())
			Expect(cmd.Run).NotTo(BeNil())

			flag := cmd.Flags().Lookup("cluster")
			Expect(flag).NotTo(BeNil())

			flag = cmd.Flags().Lookup("output")
			Expect(flag).NotTo(BeNil())
		})
	})

	Context("Execute command", func() {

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

			runner := DescribeAutoscalerRunner()
			err := runner(context.Background(), t.RosaRuntime, nil, nil)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(
				Equal("There is no cluster with identifier or name 'cluster'"))
		})

		It("Returns an error if the cluster is not ready", func() {
			cluster := MockCluster(func(c *cmv1.ClusterBuilder) {
				c.State(cmv1.ClusterStateInstalling)
			})

			t.SetCluster(cluster.Name(), cluster)
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK, FormatClusterList([]*cmv1.Cluster{cluster})))

			runner := DescribeAutoscalerRunner()
			err := runner(context.Background(), t.RosaRuntime, nil, nil)

			helper.ExpectErrorWithMessage(err, " is not yet ready")
		})

		It("Returns an error if OCM API fails to return autoscaler", func() {
			cluster := MockCluster(func(c *cmv1.ClusterBuilder) {
				c.State(cmv1.ClusterStateReady)
			})

			t.SetCluster(cluster.Name(), cluster)
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK, FormatClusterList([]*cmv1.Cluster{cluster})))
			t.ApiServer.RouteToHandler(
				"GET",
				fmt.Sprintf("/api/clusters_mgmt/v1/clusters/%s/autoscaler", cluster.ID()),
				RespondWithJSON(http.StatusInternalServerError, "{}"))

			runner := DescribeAutoscalerRunner()
			err := runner(context.Background(), t.RosaRuntime, nil, nil)

			helper.ExpectErrorWithMessage(err, "status is 500")

		})

		It("Returns an error if no autoscaler exists", func() {
			cluster := MockCluster(func(c *cmv1.ClusterBuilder) {
				c.State(cmv1.ClusterStateReady)
			})

			t.SetCluster(cluster.Name(), cluster)
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK, FormatClusterList([]*cmv1.Cluster{cluster})))
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusNotFound, "{}"))

			runner := DescribeAutoscalerRunner()
			err := runner(context.Background(), t.RosaRuntime, nil, nil)

			helper.ExpectErrorWithMessage(err, "No autoscaler exists for cluster 'cluster'")

		})

		It("Prints the autoscaler to stdout", func() {
			cluster := MockCluster(func(c *cmv1.ClusterBuilder) {
				c.State(cmv1.ClusterStateReady)
			})

			t.SetCluster(cluster.Name(), cluster)
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK, FormatClusterList([]*cmv1.Cluster{cluster})))

			autoscaler := MockAutoscaler(nil)
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK, FormatResource(autoscaler)))

			runner := DescribeAutoscalerRunner()
			err := runner(context.Background(), t.RosaRuntime, nil, nil)

			Expect(err).NotTo(HaveOccurred())
		})

		It("Prints the autoscaler in JSON", func() {
			output.SetOutput("json")
			Expect(output.HasFlag()).To(BeTrue())

			cluster := MockCluster(func(c *cmv1.ClusterBuilder) {
				c.State(cmv1.ClusterStateReady)
			})

			t.SetCluster(cluster.Name(), cluster)
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK, FormatClusterList([]*cmv1.Cluster{cluster})))

			autoscaler := MockAutoscaler(nil)
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK, FormatResource(autoscaler)))

			runner := DescribeAutoscalerRunner()
			err := runner(context.Background(), t.RosaRuntime, nil, nil)

			Expect(err).NotTo(HaveOccurred())

		})

		It("Includes Phase-2 HCP fields in JSON output", func() {
			output.SetOutput("json")
			Expect(output.HasFlag()).To(BeTrue())

			cluster := MockCluster(func(c *cmv1.ClusterBuilder) {
				c.State(cmv1.ClusterStateReady)
				c.Hypershift(cmv1.NewHypershift().Enabled(true))
			})

			t.SetCluster(cluster.Name(), cluster)
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK, FormatClusterList([]*cmv1.Cluster{cluster})))

			autoscaler := MockAutoscaler(func(a *cmv1.ClusterAutoscalerBuilder) {
				a.Expanders("Priority", "LeastWaste")
				a.MaxFreeDifferenceRatio("0.1")
				a.KubeClientQPS(200)
				a.KubeClientBurst(300)
			})
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK, FormatResource(autoscaler)))

			stdout, _, err := RunWithOutputCaptureAndArgv(
				func(r *rosa.Runtime, cmd *cobra.Command, argv []string) error {
					return DescribeAutoscalerRunner()(context.Background(), r, cmd, argv)
				}, t.RosaRuntime, nil, &[]string{})
			Expect(err).NotTo(HaveOccurred())

			var decoded map[string]interface{}
			Expect(json.Unmarshal([]byte(stdout), &decoded)).To(Succeed())

			Expect(decoded["expanders"]).To(Equal([]interface{}{"Priority", "LeastWaste"}))
			Expect(decoded["max_free_difference_ratio"]).To(Equal("0.1"))
			Expect(decoded["kube_client_qps"]).To(Equal(float64(200)))
			Expect(decoded["kube_client_burst"]).To(Equal(float64(300)))
		})

		It("Prints the autoscaler in YAML", func() {
			output.SetOutput("yaml")
			Expect(output.HasFlag()).To(BeTrue())

			cluster := MockCluster(func(c *cmv1.ClusterBuilder) {
				c.State(cmv1.ClusterStateReady)
			})

			t.SetCluster(cluster.Name(), cluster)
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK, FormatClusterList([]*cmv1.Cluster{cluster})))

			autoscaler := MockAutoscaler(nil)
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK, FormatResource(autoscaler)))

			runner := DescribeAutoscalerRunner()
			err := runner(context.Background(), t.RosaRuntime, nil, nil)

			Expect(err).NotTo(HaveOccurred())
		})
	})
})
