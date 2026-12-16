// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package seaplane_test

import (
	"context"
	"encoding/json"
	"net/http"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/ghttp"
	v1alpha1 "github.com/openshift-online/rosa-seaplane-api/api/v1alpha1/public"
	"github.com/openshift-online/rosa-seaplane-api/clientset/platform"

	"github.com/openshift/rosa/pkg/rosa"
	"github.com/openshift/rosa/pkg/seaplane"
	"github.com/openshift/rosa/pkg/test"
)

var _ = Describe("WithClusterCreateChannel", func() {
	var (
		r        *rosa.Runtime
		server   *ghttp.Server
		clusters platform.ClusterInterface
	)

	BeforeEach(func() {
		r, server = test.NewSeaplaneTestRuntime()
		client := seaplane.WithClusterCreateChannel(r.SeaplaneClient, "stable-4.22")
		clusters = client.SeaplaneV1alpha1().Clusters()
	})

	It("uses the original SDK client for image installs", func() {
		Expect(seaplane.WithClusterCreateChannel(r.SeaplaneClient, "")).To(BeIdenticalTo(r.SeaplaneClient))
	})

	It("adds only spec.channel and leaves the caller's cluster unchanged", func() {
		bundle := "test bundle contents"
		obj := &v1alpha1.Cluster{
			ObjectMeta: metav1.ObjectMeta{Name: "test-cluster", Labels: map[string]string{"test": "channel"}},
			Spec: v1alpha1.ClusterSpec{
				AdditionalTrustBundle: &bundle,
				HostedCluster: v1alpha1.HostedClusterSpecPassthrough{
					Channel: "candidate",
					Configuration: &v1alpha1.ClusterConfiguration{
						MachineConfig: &v1alpha1.MachineConfigSpec{},
						Proxy:         &v1alpha1.ProxyConfiguration{HTTPProxy: "http://proxy.example.com:8080"},
					},
				},
			},
		}
		original := obj.DeepCopy()
		data, err := json.Marshal(obj)
		Expect(err).NotTo(HaveOccurred())
		var expected map[string]any
		Expect(json.Unmarshal(data, &expected)).To(Succeed())
		expected["spec"].(map[string]any)["channel"] = "stable-4.22"
		server.AppendHandlers(ghttp.CombineHandlers(
			ghttp.VerifyRequest(http.MethodPost, "/api/v0/clusters"),
			ghttp.VerifyJSONRepresenting(expected),
			ghttp.RespondWithJSONEncoded(http.StatusCreated, map[string]any{
				"metadata": map[string]string{"name": "test-cluster", "uid": "cluster-uid"},
			}),
		))

		created, err := clusters.Create(context.Background(), obj, platform.CreateOptions{})
		Expect(err).NotTo(HaveOccurred())
		Expect(string(created.UID)).To(Equal("cluster-uid"))
		Expect(obj).To(Equal(original))
	})

	It("delegates non-create operations to the SDK", func() {
		server.AppendHandlers(ghttp.CombineHandlers(
			ghttp.VerifyRequest(http.MethodGet, "/api/v0/clusters"),
			ghttp.RespondWithJSONEncoded(http.StatusOK, map[string]any{"kind": "ClusterList", "items": []any{}}),
		))
		_, err := clusters.List(context.Background(), platform.ListOptions{})
		Expect(err).NotTo(HaveOccurred())
	})

	It("rejects a missing cluster before sending a request", func() {
		_, err := clusters.Create(context.Background(), nil, platform.CreateOptions{})
		Expect(err).To(MatchError("cluster is required"))
		Expect(server.ReceivedRequests()).To(BeEmpty())
	})

	It("preserves context cancellation", func() {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := clusters.Create(ctx, &v1alpha1.Cluster{}, platform.CreateOptions{})
		Expect(err).To(MatchError(context.Canceled))
		Expect(server.ReceivedRequests()).To(BeEmpty())
	})

	It("reports malformed API responses", func() {
		server.AppendHandlers(ghttp.RespondWith(http.StatusCreated, `{"spec":`,
			http.Header{"Content-Type": {"application/json"}}))
		_, err := clusters.Create(context.Background(), &v1alpha1.Cluster{}, platform.CreateOptions{})
		Expect(err).To(MatchError(ContainSubstring("failed to decode cluster response")))
	})

	It("preserves channel validation errors from the API", func() {
		server.AppendHandlers(ghttp.RespondWithJSONEncoded(http.StatusUnprocessableEntity, metav1.Status{
			TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
			Status:   metav1.StatusFailure,
			Code:     http.StatusUnprocessableEntity,
			Message:  "invalid cluster",
			Details: &metav1.StatusDetails{Causes: []metav1.StatusCause{
				{Field: "spec.channel", Message: "channel is unavailable"},
			}},
		}))
		_, err := clusters.Create(context.Background(), &v1alpha1.Cluster{}, platform.CreateOptions{})
		Expect(seaplane.WithAPIErrorDetails(err)).To(MatchError("invalid cluster (spec.channel: channel is unavailable)"))
	})
})
