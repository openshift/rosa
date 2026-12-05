// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package v2

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func testAWSConfig() aws.Config {
	return aws.Config{Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
		return aws.Credentials{AccessKeyID: "test-key", SecretAccessKey: strings.Repeat("x", 40), SessionToken: "test-session"}, nil
	})}
}

var _ = Describe("Account-access HTTP client", func() {
	DescribeTable("signs setup paths relative to the endpoint with identity headers and plain JSON", func(basePath string) {
		requests := make(chan *http.Request, 3)
		bodies := make(chan string, 3)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			requests <- r.Clone(context.Background())
			bodies <- string(body)
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodGet {
				_, _ = io.WriteString(w, `{"accountId":"123456789012","environmentId":"env-a","trustPolicy":{"Version":"2012-10-17"}}`)
			} else {
				if r.Method == http.MethodPost {
					w.WriteHeader(http.StatusCreated)
				}
				_, _ = io.WriteString(w, `{"assignmentId":"assignment","resourceVersion":"revision","state":"Ready"}`)
			}
		}))
		defer server.Close()
		client, err := NewClient(server.URL+basePath, testAWSConfig(), "us-east-1", "123456789012", testCallerARN)
		Expect(err).NotTo(HaveOccurred())
		assignment, err := client.Initialize(context.Background(), InitializeAWSAccountAccessRequest{Prefix: "Example", Path: "/custom/"})
		Expect(err).NotTo(HaveOccurred())
		Expect(assignment.AssignmentID).To(Equal("assignment"))
		Expect(assignment.ResourceVersion).To(Equal("revision"))
		config, err := client.Configuration(context.Background())
		Expect(err).NotTo(HaveOccurred())
		Expect(config.EnvironmentID).To(Equal("env-a"))
		_, err = client.Complete(context.Background(), ValidateAWSAccountAccessRequest{
			AssignmentID: "assignment", ResourceVersion: "revision", ConfigurationRevision: "config-revision",
		})
		Expect(err).NotTo(HaveOccurred())
		for _, expected := range []struct{ method, path, body string }{
			{http.MethodPost, "/api/v0/aws-account-access", `{"prefix":"Example","path":"/custom/"}`},
			{http.MethodGet, "/api/v0/installer-role-config", ""},
			{http.MethodPut, "/api/v0/aws-account-access", `{"assignmentId":"assignment","resourceVersion":"revision","configurationRevision":"config-revision"}`},
		} {
			request := <-requests
			Expect(request.Method).To(Equal(expected.method))
			Expect(request.URL.RequestURI()).To(Equal(strings.TrimRight(basePath, "/") + expected.path))
			body := <-bodies
			if expected.body != "" {
				Expect(body).To(MatchJSON(expected.body))
			} else {
				Expect(body).To(BeEmpty())
			}
			Expect(request.Header.Get("Authorization")).To(ContainSubstring("Credential=test-key/"))
			Expect(request.Header.Get("Authorization")).To(ContainSubstring("/us-east-1/execute-api/aws4_request"))
			Expect(request.Header.Get("Authorization")).To(ContainSubstring("x-amz-account-id"))
			Expect(request.Header.Get("Authorization")).To(ContainSubstring("x-amz-caller-arn"))
			Expect(request.Header.Get("X-Amz-Account-Id")).To(Equal("123456789012"))
			Expect(request.Header.Get("X-Amz-Caller-Arn")).To(Equal(testCallerARN))
			Expect(request.Header.Get("X-Amz-Security-Token")).To(Equal("test-session"))
			Expect(request.Header.Get("X-RH-SSO-Authorization")).To(BeEmpty())
			// Verify the signature covers the actual body and caller identity.
			signed := request.Clone(context.Background())
			signed.URL.Scheme = "http"
			signed.URL.Host = request.Host
			signed.Header.Del("Accept-Encoding") // Added by net/http after signing.
			digest := sha256.Sum256([]byte(body))
			signingTime, parseErr := time.Parse("20060102T150405Z", request.Header.Get("X-Amz-Date"))
			Expect(parseErr).NotTo(HaveOccurred())
			credentials, retrieveErr := testAWSConfig().Credentials.Retrieve(context.Background())
			Expect(retrieveErr).NotTo(HaveOccurred())
			signingErr := v4.NewSigner().SignHTTP(context.Background(), credentials, signed, hex.EncodeToString(digest[:]),
				"execute-api", "us-east-1", signingTime)
			Expect(signingErr).NotTo(HaveOccurred())
			Expect(signed.Header.Get("Authorization")).To(Equal(request.Header.Get("Authorization")))

		}
	},
		Entry("root endpoint", ""),
		Entry("root endpoint with trailing slash", "/"),
		Entry("API Gateway stage", "/prod"),
		Entry("API Gateway stage with trailing slash", "/prod/"),
		Entry("multiple base path segments", "/gateway/prod"),
		Entry("escaped base path", "/gateway%20stage/prod/"),
	)

	It("preserves structured Kubernetes Status errors and field causes", func() {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Conflict","message":"stale assignment","details":{"causes":[{"field":"revision","message":"changed"}]}}`)
		}))
		defer server.Close()
		client, err := NewClient(server.URL, testAWSConfig(), "us-east-1", "123456789012", testCallerARN)
		Expect(err).NotTo(HaveOccurred())
		_, err = client.Configuration(context.Background())
		Expect(apierrors.IsConflict(err)).To(BeTrue())
		var status apierrors.APIStatus
		Expect(errors.As(err, &status)).To(BeTrue())
		Expect(status.Status().Code).To(Equal(int32(http.StatusConflict)))
		Expect(status.Status().Details.Causes[0].Field).To(Equal("revision"))
	})

	It("reports the stage path, gateway denial and request ID without dumping the response", func() {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Amzn-ErrorType", "AccessDeniedException")
			w.Header().Set("X-Amzn-RequestId", "test-request-id")
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"message":"Access Denied","systemUseNotification":"response field not needed for diagnostics"}`)
		}))
		defer server.Close()
		client, err := NewClient(server.URL+"/prod", testAWSConfig(), "us-east-1", testAccountID, testCallerARN)
		Expect(err).NotTo(HaveOccurred())
		_, err = client.Initialize(context.Background(), InitializeAWSAccountAccessRequest{Prefix: "Example", Path: "/"})
		Expect(err).To(MatchError(ContainSubstring("POST /prod/api/v0/aws-account-access failed: 403 Forbidden: Access Denied")))
		Expect(err).To(MatchError(ContainSubstring("AccessDeniedException")))
		Expect(err).To(MatchError(ContainSubstring("request ID: test-request-id")))
		Expect(err.Error()).NotTo(ContainSubstring("systemUseNotification"))
		var status apierrors.APIStatus
		Expect(errors.As(err, &status)).To(BeTrue())
		Expect(status.Status().Code).To(Equal(int32(http.StatusForbidden)))
	})

	DescribeTable("handles invalid success bodies and non-JSON failures", func(code int, body string, expected string) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
			_, _ = io.WriteString(w, body)
		}))
		defer server.Close()
		client, err := NewClient(server.URL, testAWSConfig(), "us-east-1", "123456789012", testCallerARN)
		Expect(err).NotTo(HaveOccurred())
		_, err = client.Configuration(context.Background())
		Expect(err).To(MatchError(ContainSubstring(expected)))
	},
		Entry("bad success JSON", 200, "broken", "failed to decode"),
		Entry("trailing data", 200, `{} {}`, "failed to decode"),
		Entry("gateway failure", 502, "bad gateway", "502 Bad Gateway"),
	)

	It("honors cancellation before signing", func() {
		client, err := NewClient("http://localhost", testAWSConfig(), "us-east-1", "123456789012", testCallerARN)
		Expect(err).NotTo(HaveOccurred())
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err = client.Configuration(ctx)
		Expect(errors.Is(err, context.Canceled)).To(BeTrue())
	})

	It("bounds HTTP calls even without a caller deadline", func() {
		release := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
		defer server.Close()
		defer close(release)
		client, err := NewClient(server.URL, testAWSConfig(), "us-east-1", "123456789012", testCallerARN)
		Expect(err).NotTo(HaveOccurred())
		client.httpClient.Timeout = 20 * time.Millisecond
		_, err = client.Configuration(context.Background())
		Expect(errors.Is(err, context.DeadlineExceeded)).To(BeTrue())
	})

	It("does not follow signed redirects", func() {
		var redirected atomic.Bool
		destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			redirected.Store(true)
		}))
		defer destination.Close()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
		}))
		defer server.Close()
		client, err := NewClient(server.URL, testAWSConfig(), "us-east-1", "123456789012", testCallerARN)
		Expect(err).NotTo(HaveOccurred())
		_, err = client.Configuration(context.Background())
		Expect(err).To(HaveOccurred())
		Expect(redirected.Load()).To(BeFalse())
	})

	It("rejects invalid endpoints or incomplete runtime configuration", func() {
		for _, endpoint := range []string{"bad", "://", "https://user:pass@host", "https://host?accountId=other", "https://host#fragment"} {
			_, err := NewClient(endpoint, testAWSConfig(), "us-east-1", "123456789012", testCallerARN)
			Expect(err).To(HaveOccurred())
		}
		_, err := NewClient("https://example.com", aws.Config{}, "us-east-1", "123456789012", testCallerARN)
		Expect(err).To(HaveOccurred())
	})

	It("decodes every configuration field in the wire contract", func() {
		config := testConfiguration()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode(config) }))
		defer server.Close()
		client, err := NewClient(server.URL, testAWSConfig(), "us-east-1", "123456789012", testCallerARN)
		Expect(err).NotTo(HaveOccurred())
		actual, err := client.Configuration(context.Background())
		Expect(err).NotTo(HaveOccurred())
		Expect(actual).To(Equal(config))
	})
})

// responseTransport lets cleanup tests inspect the body returned to the client.
type responseTransport func(*http.Request) (*http.Response, error)

func (f responseTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

type trackedResponseBody struct {
	io.Reader
	closed bool
}

func (b *trackedResponseBody) Close() error { b.closed = true; return nil }

var _ = Describe("Account-access response cleanup", func() {
	DescribeTable("closes response bodies", func(code int, body string) {
		client, err := NewClient("http://localhost", testAWSConfig(), "us-east-1", testAccountID, testCallerARN)
		Expect(err).NotTo(HaveOccurred())
		responseBody := &trackedResponseBody{Reader: strings.NewReader(body)}
		client.httpClient.Transport = responseTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: code, Status: http.StatusText(code), Body: responseBody}, nil
		})
		_, _ = client.Configuration(context.Background())
		Expect(responseBody.closed).To(BeTrue())
	}, Entry("success", 200, `{}`), Entry("status error", 409, `{"kind":"Status","message":"conflict"}`),
		Entry("decode error", 200, `broken`))
})
