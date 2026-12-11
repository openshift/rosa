// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package seaplane

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	clientcmdlatest "k8s.io/client-go/tools/clientcmd/api/latest"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	seaplaneclientset "github.com/openshift-online/rosa-seaplane-api/clientset"
	hfrest "github.com/openshift-online/rosa-seaplane-api/clientset/rest"
)

var _ = Describe("Hosted-cluster token", func() {
	const (
		apiURL    = "https://api.example.com"
		callerARN = "arn:aws:iam::123456789012:role/dev"
	)
	var (
		expires  time.Time
		requests atomic.Int32
		respond  http.HandlerFunc
		client   seaplaneclientset.Interface
	)

	writeStatus := func(w http.ResponseWriter, code int, message string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		Expect(json.NewEncoder(w).Encode(map[string]any{
			"apiVersion": "v1", "kind": "Status", "status": "Failure", "code": code, "message": message,
		})).To(Succeed())
	}

	BeforeEach(func() {
		expires = time.Now().UTC().Add(15 * time.Minute).Truncate(time.Second)
		requests.Store(0)
		respond = func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			Expect(json.NewEncoder(w).Encode(map[string]any{
				"token": "example.jwt.signature", "expirationTimestamp": expires,
			})).To(Succeed())
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer GinkgoRecover()
			requests.Add(1)
			Expect(r.Method).To(Equal(http.MethodPost))
			Expect(r.URL.Path).To(Equal("/api/v0/clusters/my-cluster/token"))
			Expect(r.Header.Get("Authorization")).To(HavePrefix("AWS4-HMAC-SHA256"))
			respond(w, r)
		}))
		DeferCleanup(server.Close)
		var err error
		client, err = seaplaneclientset.NewForConfig(&hfrest.Config{
			Host: server.URL, Region: "us-east-1", AccountID: "123456789012",
			AWSConfig: aws.Config{Credentials: credentials.NewStaticCredentialsProvider("example", "example", "")},
		})
		Expect(err).NotTo(HaveOccurred())
	})

	It("exchanges the signed cluster subresource response for a v1 exec credential", func(ctx SpecContext) {
		credential, storeErr, err := ClusterToken(ctx, client, "my-cluster", nil)
		Expect(storeErr).NotTo(HaveOccurred())
		Expect(err).NotTo(HaveOccurred())
		Expect(credential.Kind).To(Equal("ExecCredential"))
		Expect(credential.APIVersion).To(Equal("client.authentication.k8s.io/v1"))
		Expect(credential.Status.Token).To(Equal("example.jwt.signature"))
		Expect(credential.Status.ExpirationTimestamp.Time).To(Equal(expires.Add(-tokenExpirySkew)),
			"kubectl must stop using the token before the server's expiry")
	})

	It("reuses a cached token across invocations until it nears expiry", func(ctx SpecContext) {
		cache := NewTokenCache(GinkgoT().TempDir(), apiURL, "us-east-1", callerARN, "my-cluster")
		for range 3 {
			credential, storeErr, err := ClusterToken(ctx, client, "my-cluster", cache)
			Expect(storeErr).NotTo(HaveOccurred())
			Expect(err).NotTo(HaveOccurred())
			Expect(credential.Status.Token).To(Equal("example.jwt.signature"))
		}
		Expect(requests.Load()).To(BeEquivalentTo(1))

		// Close enough to expiry that kubectl would need a new one almost at once.
		cache.now = func() time.Time { return expires.Add(-tokenExpirySkew - tokenMinRemaining) }
		_, storeErr, err := ClusterToken(ctx, client, "my-cluster", cache)
		Expect(err).NotTo(HaveOccurred())
		Expect(storeErr).NotTo(HaveOccurred())
		Expect(requests.Load()).To(BeEquivalentTo(2))
	})

	It("keeps the cached token private to its owner", func(ctx SpecContext) {
		dir := filepath.Join(GinkgoT().TempDir(), "cache")
		cache := NewTokenCache(dir, apiURL, "us-east-1", callerARN, "my-cluster")
		_, storeErr, err := ClusterToken(ctx, client, "my-cluster", cache)
		Expect(err).NotTo(HaveOccurred())
		Expect(storeErr).NotTo(HaveOccurred())
		info, err := os.Stat(cache.path)
		Expect(err).NotTo(HaveOccurred())
		Expect(info.Mode().Perm()).To(Equal(os.FileMode(0o600)))
		info, err = os.Stat(dir)
		Expect(err).NotTo(HaveOccurred())
		Expect(info.Mode().Perm()).To(Equal(os.FileMode(0o700)))
	})

	It("never shares a cache entry between identities, endpoints or clusters", func() {
		dir := GinkgoT().TempDir()
		base := NewTokenCache(dir, apiURL, "us-east-1", callerARN, "my-cluster").path
		Expect(NewTokenCache(dir, apiURL, "us-east-1", callerARN, "my-cluster").path).To(Equal(base))
		for _, other := range []*TokenCache{
			NewTokenCache(dir, apiURL, "us-east-1", "arn:aws:iam::123456789012:role/other", "my-cluster"),
			NewTokenCache(dir, "https://other.example.com", "us-east-1", callerARN, "my-cluster"),
			NewTokenCache(dir, apiURL, "eu-west-1", callerARN, "my-cluster"),
			NewTokenCache(dir, apiURL, "us-east-1", callerARN, "other-cluster"),
		} {
			Expect(other.path).NotTo(Equal(base))
		}
	})

	It("treats an unreadable cache entry as a miss", func(ctx SpecContext) {
		cache := NewTokenCache(GinkgoT().TempDir(), apiURL, "us-east-1", callerARN, "my-cluster")
		Expect(os.WriteFile(cache.path, []byte("not json"), 0o600)).To(Succeed())
		credential, storeErr, err := ClusterToken(ctx, client, "my-cluster", cache)
		Expect(storeErr).NotTo(HaveOccurred())
		Expect(err).NotTo(HaveOccurred())
		Expect(credential.Status.Token).To(Equal("example.jwt.signature"))
		Expect(requests.Load()).To(BeEquivalentTo(1))
	})

	DescribeTable("rejects a token too close to expiry to use, pointing at the clock",
		func(ctx SpecContext, remaining time.Duration) {
			expires = time.Now().Add(remaining)
			_, _, err := ClusterToken(ctx, client, "my-cluster", nil)
			Expect(err).To(MatchError(ContainSubstring("check that this machine's clock is correct")))
		},
		Entry("already expired", -time.Minute),
		Entry("would be reported to kubectl as already expired", 30*time.Second),
		Entry("would need replacing again within seconds", 90*time.Second),
	)

	It("still returns the credential when the cache cannot be written", func(ctx SpecContext) {
		// A regular file where the cache directory should be makes every write fail.
		blocked := filepath.Join(GinkgoT().TempDir(), "not-a-directory")
		Expect(os.WriteFile(blocked, nil, 0o600)).To(Succeed())
		cache := NewTokenCache(blocked, apiURL, "us-east-1", callerARN, "my-cluster")
		credential, storeErr, err := ClusterToken(ctx, client, "my-cluster", cache)
		Expect(err).NotTo(HaveOccurred())
		Expect(storeErr).To(HaveOccurred())
		Expect(credential.Status.Token).To(Equal("example.jwt.signature"))
	})

	It("leaves only the cache entry behind after writing it", func(ctx SpecContext) {
		dir := GinkgoT().TempDir()
		cache := NewTokenCache(dir, apiURL, "us-east-1", callerARN, "my-cluster")
		_, storeErr, err := ClusterToken(ctx, client, "my-cluster", cache)
		Expect(err).NotTo(HaveOccurred())
		Expect(storeErr).NotTo(HaveOccurred())
		entries, err := os.ReadDir(dir)
		Expect(err).NotTo(HaveOccurred())
		Expect(entries).To(HaveLen(1))
		Expect(entries[0].Name()).To(Equal(filepath.Base(cache.path)))
	})

	It("gives up on a Platform API that does not answer", func(ctx SpecContext) {
		DeferCleanup(func(previous time.Duration) { platformAPITimeout = previous }, platformAPITimeout)
		platformAPITimeout = 200 * time.Millisecond
		release := make(chan struct{})
		DeferCleanup(func() { close(release) })
		respond = func(http.ResponseWriter, *http.Request) { <-release }
		_, _, err := ClusterToken(ctx, client, "my-cluster", nil)
		Expect(err).To(HaveOccurred())
	})

	DescribeTable("explains why a token was refused",
		func(ctx SpecContext, code int, message, want string) {
			respond = func(w http.ResponseWriter, _ *http.Request) { writeStatus(w, code, message) }
			cache := NewTokenCache(GinkgoT().TempDir(), apiURL, "us-east-1", callerARN, "my-cluster")
			_, _, err := ClusterToken(ctx, client, "my-cluster", cache)
			Expect(err).To(MatchError(ContainSubstring(want)))
			_, cached := cache.Load()
			Expect(cached).To(BeFalse(), "a refusal must not be cached")
		},
		Entry("login not enabled on the cluster", http.StatusNotFound,
			"CLUSTER-TOKEN-001: AWS IAM login is unavailable for this cluster", "has no AWS IAM login issuer"),
		Entry("cluster does not exist", http.StatusNotFound,
			"CLUSTERS-MGMT-GET-002: Cluster not found", `cluster "my-cluster" not found`),
		Entry("unsupported identity", http.StatusForbidden,
			"CLUSTER-TOKEN-002: Cluster login requires an IAM user or role identity", "log in as an IAM user"),
		Entry("no Cedar grant", http.StatusForbidden,
			"AUTHZ-001: Access denied", "ClusterAuthenticate"),
	)
})

var _ = Describe("Hosted-cluster kubeconfig", func() {
	var (
		port   int
		client seaplaneclientset.Interface
	)

	BeforeEach(func() {
		port = 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer GinkgoRecover()
			Expect(r.Method).To(Equal(http.MethodGet))
			Expect(r.URL.Path).To(Equal("/api/v0/clusters/my-cluster"))
			w.Header().Set("Content-Type", "application/json")
			endpoint := map[string]any{}
			if port >= 0 {
				endpoint = map[string]any{"host": "api.my-cluster.example.com", "port": port}
			}
			Expect(json.NewEncoder(w).Encode(map[string]any{
				"apiVersion": "seaplane.io/v1alpha1", "kind": "Cluster",
				"metadata": map[string]any{"name": "my-cluster"},
				"status":   map[string]any{"controlPlaneEndpoint": endpoint},
			})).To(Succeed())
		}))
		DeferCleanup(server.Close)
		var err error
		client, err = seaplaneclientset.NewForConfig(&hfrest.Config{
			Host: server.URL, Region: "us-east-1", AccountID: "123456789012",
			AWSConfig: aws.Config{Credentials: credentials.NewStaticCredentialsProvider("example", "example", "")},
		})
		Expect(err).NotTo(HaveOccurred())
	})

	load := func(data []byte) *clientcmdapi.Config {
		obj, err := runtime_Decode(data)
		Expect(err).NotTo(HaveOccurred())
		return obj
	}

	It("writes an exec plugin kubeconfig for the cluster endpoint", func(ctx SpecContext) {
		// Pinned so the assertion covers the path that actually gets written.
		kubeconfigExecutable = func() (string, error) { return "/opt/rosa/bin/rosa", nil }
		DeferCleanup(func() { kubeconfigExecutable = os.Executable })
		port = 443
		data, err := ClusterKubeconfig(ctx, client, "my-cluster", "https://api.example.com", "us-east-1", "dev")
		Expect(err).NotTo(HaveOccurred())
		config := load(data)
		Expect(config.CurrentContext).To(Equal("my-cluster"))
		Expect(config.Clusters["my-cluster"].Server).To(Equal("https://api.my-cluster.example.com:443"))
		exec := config.AuthInfos["my-cluster"].Exec
		Expect(exec.Command).To(Equal("/opt/rosa/bin/rosa"))
		Expect(exec.APIVersion).To(Equal("client.authentication.k8s.io/v1"))
		Expect(exec.InteractiveMode).To(Equal(clientcmdapi.NeverExecInteractiveMode))
		Expect(exec.Args).To(Equal([]string{"create", "token", "--cluster", "my-cluster",
			"--seaplane-url", "https://api.example.com", "--region", "us-east-1", "--profile", "dev"}))
	})

	It("defaults to the absolute path of the running binary", func(ctx SpecContext) {
		data, err := ClusterKubeconfig(ctx, client, "my-cluster", "https://api.example.com", "", "")
		Expect(err).NotTo(HaveOccurred())
		command := load(data).AuthInfos["my-cluster"].Exec.Command
		Expect(filepath.IsAbs(command)).To(BeTrue())
	})

	It("fails when the running binary cannot be resolved", func(ctx SpecContext) {
		kubeconfigExecutable = func() (string, error) { return "", errors.New("no executable") }
		DeferCleanup(func() { kubeconfigExecutable = os.Executable })
		_, err := ClusterKubeconfig(ctx, client, "my-cluster", "https://api.example.com", "", "")
		Expect(err).To(MatchError(ContainSubstring("resolve ROSA executable for kubeconfig")))
	})

	It("leaves out an unset region and profile and defaults the port", func(ctx SpecContext) {
		data, err := ClusterKubeconfig(ctx, client, "my-cluster", "https://api.example.com", "", "")
		Expect(err).NotTo(HaveOccurred())
		config := load(data)
		Expect(config.Clusters["my-cluster"].Server).To(Equal("https://api.my-cluster.example.com:6443"))
		Expect(config.AuthInfos["my-cluster"].Exec.Args).To(Equal([]string{"create", "token", "--cluster", "my-cluster",
			"--seaplane-url", "https://api.example.com"}))
	})

	It("refuses a cluster without a control plane endpoint", func(ctx SpecContext) {
		port = -1
		_, err := ClusterKubeconfig(ctx, client, "my-cluster", "https://api.example.com", "", "")
		Expect(err).To(MatchError(ContainSubstring("no control plane endpoint")))
	})
})

func runtime_Decode(data []byte) (*clientcmdapi.Config, error) {
	obj, _, err := clientcmdlatest.Codec.Decode(data, nil, nil)
	if err != nil {
		return nil, err
	}
	return obj.(*clientcmdapi.Config), nil
}
