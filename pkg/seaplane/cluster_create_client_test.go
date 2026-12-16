// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package seaplane

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"

	"go.uber.org/mock/gomock"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/rest"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	v1alpha1 "github.com/openshift-online/rosa-seaplane-api/api/v1alpha1/public"
	seaplanescheme "github.com/openshift-online/rosa-seaplane-api/clientset/generated/scheme"
	"github.com/openshift-online/rosa-seaplane-api/clientset/platform"

	seaplanemocks "github.com/openshift/rosa/pkg/seaplane/mocks"
)

var _ = Describe("WithClusterCreateFields", func() {
	It("uses the SDK directly for an image install without proxy settings", func() {
		client := seaplanemocks.NewMockInterface(gomock.NewController(GinkgoT()))
		Expect(WithClusterCreateFields(client, ClusterCreateFields{})).To(BeIdenticalTo(client))
	})

	DescribeTable("adds create fields while preserving the SDK request and caller's object",
		func(includeProxy, includeBundle, existingConfiguration bool, channel string) {
			obj := &v1alpha1.Cluster{
				ObjectMeta: metav1.ObjectMeta{Name: "test-cluster", Labels: map[string]string{"test": "proxy"}},
				Spec:       v1alpha1.ClusterSpec{HostedCluster: v1alpha1.HostedClusterSpecPassthrough{Channel: "candidate"}},
			}
			if existingConfiguration {
				obj.Spec.HostedCluster.Configuration = &v1alpha1.ClusterConfiguration{
					MachineConfig: &v1alpha1.MachineConfigSpec{},
				}
			}
			original := obj.DeepCopy()
			data, err := json.Marshal(obj)
			Expect(err).NotTo(HaveOccurred())
			var expected map[string]any
			Expect(json.Unmarshal(data, &expected)).To(Succeed())
			bundleFile := ""
			if includeBundle {
				bundleFile = filepath.Join(GinkgoT().TempDir(), "bundle.pem")
				Expect(os.WriteFile(bundleFile, []byte("test bundle contents"), 0600)).To(Succeed())
			}
			var proxy *ClusterProxy
			if includeProxy {
				proxy = &ClusterProxy{HTTPProxy: "http://proxy.example.com:8080", NoProxy: "quay.io"}
			}
			seaplaneClient, _ := clusterCreateTestClient(func(w http.ResponseWriter, req *http.Request) {
				Expect(req.Method).To(Equal(http.MethodPost))
				Expect(req.URL.Path).To(Equal("/clusters"))
				var body map[string]any
				Expect(json.NewDecoder(req.Body).Decode(&body)).To(Succeed())
				spec := body["spec"].(map[string]any)
				if channel != "" {
					Expect(spec["channel"]).To(Equal(channel))
					delete(spec, "channel")
				}
				hosted := spec["hostedCluster"].(map[string]any)
				if includeProxy {
					configuration := hosted["configuration"].(map[string]any)
					Expect(configuration["proxy"]).To(Equal(map[string]any{
						"httpProxy": "http://proxy.example.com:8080", "noProxy": "quay.io",
					}))
					delete(configuration, "proxy")
					if !existingConfiguration {
						delete(hosted, "configuration")
					}
				}
				if includeBundle {
					Expect(spec["additionalTrustBundle"]).To(Equal("test bundle contents"))
					delete(spec, "additionalTrustBundle")
				}
				Expect(body).To(Equal(expected))
				_, err := w.Write([]byte(`{"metadata":{"name":"test-cluster","uid":"cluster-uid"}}`))
				Expect(err).NotTo(HaveOccurred())
			})
			fields := ClusterCreateFields{Channel: channel, Proxy: proxy, TrustBundleFile: bundleFile}
			client := WithClusterCreateFields(seaplaneClient, fields)
			created, err := client.SeaplaneV1alpha1().Clusters().Create(context.Background(), obj, platform.CreateOptions{})
			Expect(err).NotTo(HaveOccurred())
			Expect(string(created.UID)).To(Equal("cluster-uid"))
			Expect(obj).To(Equal(original))
		},
		Entry("proxy with existing configuration", true, false, true, ""),
		Entry("proxy with no configuration", true, false, false, ""),
		Entry("bundle only", false, true, true, ""),
		Entry("channel, proxy and bundle", true, true, true, "stable-4.22"),
		Entry("channel only", false, false, false, "stable-4.22"),
	)

	It("delegates non-create operations to the original SDK client", func() {
		seaplaneClient, clusters := clusterCreateTestClient(func(http.ResponseWriter, *http.Request) { Fail("unexpected request") })
		clusters.EXPECT().List(gomock.Any(), platform.ListOptions{}).Return(&v1alpha1.ClusterList{}, nil)
		client := WithClusterCreateFields(seaplaneClient, ClusterCreateFields{Channel: "stable-4.22"})
		_, err := client.SeaplaneV1alpha1().Clusters().
			List(context.Background(), platform.ListOptions{})
		Expect(err).NotTo(HaveOccurred())
	})

	It("rejects missing clusters before sending a request", func() {
		seaplaneClient, _ := clusterCreateTestClient(func(http.ResponseWriter, *http.Request) { Fail("unexpected request") })
		client := WithClusterCreateFields(seaplaneClient, ClusterCreateFields{Channel: "stable-4.22"})
		_, err := client.SeaplaneV1alpha1().Clusters().
			Create(context.Background(), nil, platform.CreateOptions{})
		Expect(err).To(MatchError("cluster is required"))
	})

	It("reports missing bundle files before sending a request", func() {
		seaplaneClient, _ := clusterCreateTestClient(func(http.ResponseWriter, *http.Request) { Fail("unexpected request") })
		fields := ClusterCreateFields{TrustBundleFile: filepath.Join(GinkgoT().TempDir(), "missing.pem")}
		client := WithClusterCreateFields(seaplaneClient, fields)
		_, err := client.SeaplaneV1alpha1().Clusters().Create(context.Background(), &v1alpha1.Cluster{}, platform.CreateOptions{})
		Expect(err).To(MatchError(ContainSubstring("failed to read additional trust bundle file")))
	})

	It("preserves context cancellation", func() {
		seaplaneClient, _ := clusterCreateTestClient(func(http.ResponseWriter, *http.Request) { Fail("unexpected request") })
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		client := WithClusterCreateFields(seaplaneClient, ClusterCreateFields{Channel: "stable-4.22"})
		_, err := client.SeaplaneV1alpha1().Clusters().
			Create(ctx, &v1alpha1.Cluster{}, platform.CreateOptions{})
		Expect(err).To(MatchError(ContainSubstring("context canceled")))
	})

	It("reports malformed API responses", func() {
		seaplaneClient, _ := clusterCreateTestClient(func(w http.ResponseWriter, _ *http.Request) {
			_, err := w.Write([]byte(`{"spec":`))
			Expect(err).NotTo(HaveOccurred())
		})
		client := WithClusterCreateFields(seaplaneClient, ClusterCreateFields{Channel: "stable-4.22"})
		_, err := client.SeaplaneV1alpha1().Clusters().
			Create(context.Background(), &v1alpha1.Cluster{}, platform.CreateOptions{})
		Expect(err).To(MatchError(ContainSubstring("failed to decode cluster response")))
	})
})

func clusterCreateTestClient(handler http.HandlerFunc) (*seaplanemocks.MockInterface, *seaplanemocks.MockClusterInterface) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		defer GinkgoRecover()
		w.Header().Set("Content-Type", "application/json")
		handler(w, req)
	}))
	DeferCleanup(server.Close)
	baseURL, err := url.Parse(server.URL)
	Expect(err).NotTo(HaveOccurred())
	client, err := rest.NewRESTClient(baseURL, "", rest.ClientContentConfig{Negotiator: runtime.NewClientNegotiator(seaplanescheme.Codecs.WithoutConversion(), schema.GroupVersion{Version: "v1"})}, nil, server.Client())
	Expect(err).NotTo(HaveOccurred())
	ctrl := gomock.NewController(GinkgoT())
	seaplaneClient := seaplanemocks.NewMockInterface(ctrl)
	v1 := seaplanemocks.NewMockV1alpha1PublicInterface(ctrl)
	clusters := seaplanemocks.NewMockClusterInterface(ctrl)
	seaplaneClient.EXPECT().SeaplaneV1alpha1().Return(v1).AnyTimes()
	v1.EXPECT().Clusters().Return(clusters).AnyTimes()
	v1.EXPECT().RESTClient().Return(client).AnyTimes()
	return seaplaneClient, clusters
}
