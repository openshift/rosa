// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package seaplane

import (
	"context"
	"io"
	"net/http"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/ghttp"
	seaplaneclient "github.com/openshift-online/rosa-seaplane-api/clientset"
	seaplanerest "github.com/openshift-online/rosa-seaplane-api/clientset/rest"
)

var _ = Describe("Platform API image mirrors", func() {
	var client *ImageMirrorClient
	var sdkClient *seaplaneclient.Clientset
	var server *ghttp.Server
	BeforeEach(func() {
		server = ghttp.NewServer()
		DeferCleanup(server.Close)
		var err error
		sdkClient, err = seaplaneclient.NewForConfig(&seaplanerest.Config{
			Host: server.URL() + "/stage", Region: "us-east-1", AccountID: "123456789012",
			AWSConfig: aws.Config{Credentials: credentials.NewStaticCredentialsProvider("test", "test", "")},
		})
		Expect(err).NotTo(HaveOccurred())
		client = NewImageMirrorClient(sdkClient)
	})

	It("creates an image mirror using the signed cluster-scoped transport", func() {
		server.AppendHandlers(ghttp.CombineHandlers(
			ghttp.VerifyRequest("POST", "/stage/api/v0/clusters/cluster-1/image_mirrors"),
			ghttp.VerifyJSON(`{"id":"corp-registry","type":"digest",`+
				`"source":"registry.example.com/team","mirrors":["mirror.corp.com/team"]}`),
			func(_ http.ResponseWriter, req *http.Request) {
				Expect(req.Header.Get("Authorization")).To(HavePrefix("AWS4-HMAC-SHA256 "))
				Expect(req.Header.Get("X-Amz-Account-Id")).To(Equal("123456789012"))
			},
			ghttp.RespondWithJSONEncoded(http.StatusCreated, map[string]any{
				"id": "corp-registry", "type": "digest", "source": "registry.example.com/team",
				"mirrors": []string{"mirror.corp.com/team"}, "creationTimestamp": "2026-12-03T12:00:00Z",
			}),
		))
		mirror, err := client.Create(context.Background(), "cluster-1", ImageMirror{
			ID: "corp-registry", Type: ImageMirrorTypeDigest,
			Source: "registry.example.com/team", Mirrors: []string{"mirror.corp.com/team"},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(mirror.ID).To(Equal("corp-registry"))
		Expect(mirror.Source).To(Equal("registry.example.com/team"))
		Expect(mirror.Mirrors).To(Equal([]string{"mirror.corp.com/team"}))
		Expect(mirror.CreationTimestamp).NotTo(BeNil())
	})

	It("lists image mirrors and defaults an omitted type to digest", func() {
		server.AppendHandlers(ghttp.CombineHandlers(
			ghttp.VerifyRequest("GET", "/stage/api/v0/clusters/cluster-1/image_mirrors"),
			ghttp.RespondWithJSONEncoded(http.StatusOK, map[string]any{
				"kind": "ImageMirrorList", "total": 1,
				"items": []map[string]any{{
					"id": "corp-registry", "source": "registry.example.com/team",
					"mirrors": []string{"mirror.corp.com/team"},
				}},
			}),
		))
		mirrors, err := client.List(context.Background(), "cluster-1")
		Expect(err).NotTo(HaveOccurred())
		Expect(mirrors).To(HaveLen(1))
		Expect(mirrors[0].Type).To(Equal(ImageMirrorTypeDigest))
		Expect(mirrors[0].Mirrors).To(Equal([]string{"mirror.corp.com/team"}))
	})

	It("returns an empty collection for a cluster without image mirrors", func() {
		server.AppendHandlers(ghttp.RespondWith(http.StatusOK, `{"items":[]}`,
			http.Header{"Content-Type": {"application/json"}}))
		mirrors, err := client.List(context.Background(), "cluster-1")
		Expect(err).NotTo(HaveOccurred())
		Expect(mirrors).To(Equal([]ImageMirror{}))
	})

	It("gets one image mirror by ID", func() {
		server.AppendHandlers(ghttp.CombineHandlers(
			ghttp.VerifyRequest("GET", "/stage/api/v0/clusters/cluster-1/image_mirrors/corp-registry"),
			ghttp.RespondWithJSONEncoded(http.StatusOK, map[string]any{
				"id": "corp-registry", "type": "digest", "source": "registry.example.com/team",
				"mirrors": []string{"mirror.corp.com/team"},
			}),
		))
		mirror, err := client.Get(context.Background(), "cluster-1", "corp-registry")
		Expect(err).NotTo(HaveOccurred())
		Expect(mirror.ID).To(Equal("corp-registry"))
	})

	It("replaces only the mirrors list on update", func() {
		server.AppendHandlers(ghttp.CombineHandlers(
			ghttp.VerifyRequest("PATCH", "/stage/api/v0/clusters/cluster-1/image_mirrors/corp-registry"),
			func(_ http.ResponseWriter, req *http.Request) {
				Expect(req.Header.Get("Content-Type")).To(HavePrefix("application/merge-patch+json"))
				body, err := io.ReadAll(req.Body)
				Expect(err).NotTo(HaveOccurred())
				Expect(body).To(MatchJSON(`{"mirrors":["backup.corp.com/team"]}`))
			},
			ghttp.RespondWithJSONEncoded(http.StatusOK, map[string]any{
				"id": "corp-registry", "type": "digest", "source": "registry.example.com/team",
				"mirrors": []string{"backup.corp.com/team"}, "lastUpdateTimestamp": "2026-12-03T12:30:00Z",
			}),
		))
		mirror, err := client.Update(context.Background(), "cluster-1", "corp-registry", []string{"backup.corp.com/team"})
		Expect(err).NotTo(HaveOccurred())
		Expect(mirror.Mirrors).To(Equal([]string{"backup.corp.com/team"}))
		Expect(mirror.LastUpdateTimestamp).NotTo(BeNil())
	})

	It("deletes an image mirror by ID", func() {
		server.AppendHandlers(ghttp.CombineHandlers(
			ghttp.VerifyRequest("DELETE", "/stage/api/v0/clusters/cluster-1/image_mirrors/corp-registry"),
			ghttp.RespondWith(http.StatusNoContent, nil),
		))
		Expect(client.Delete(context.Background(), "cluster-1", "corp-registry")).To(Succeed())
	})

	It("rejects missing arguments without sending a request", func() {
		_, err := client.Create(context.Background(), "", ImageMirror{})
		Expect(err).To(MatchError("cluster name is required"))
		_, err = client.Update(context.Background(), "cluster-1", "", nil)
		Expect(err).To(MatchError("image mirror ID is required"))
		Expect(client.Delete(context.Background(), "cluster-1", "")).To(MatchError("image mirror ID is required"))
		Expect(server.ReceivedRequests()).To(BeEmpty())
	})

	It("surfaces field-level validation causes from the API", func() {
		server.AppendHandlers(ghttp.RespondWithJSONEncoded(http.StatusUnprocessableEntity, map[string]any{
			"kind": "Status", "apiVersion": "v1", "status": "Failure",
			"message": "IMAGE-MIRROR-VALIDATION-001: Invalid image mirror",
			"reason":  "Invalid", "code": http.StatusUnprocessableEntity,
			"details": map[string]any{"causes": []map[string]any{{
				"reason": "FieldValueInvalid", "field": "source", "message": "must be a canonical registry/repository reference",
			}}},
		}))
		_, err := client.Create(context.Background(), "cluster-1", ImageMirror{
			ID: "corp-registry", Source: "invalid", Mirrors: []string{"mirror.corp.com/team"},
		})
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("Invalid image mirror"))
		Expect(err.Error()).To(ContainSubstring("source: must be a canonical registry/repository reference"))
	})

	It("rejects malformed success responses", func() {
		server.AppendHandlers(ghttp.RespondWith(http.StatusCreated, `{"id":""}`,
			http.Header{"Content-Type": {"application/json"}}))
		_, err := client.Create(context.Background(), "cluster-1", ImageMirror{
			ID: "corp-registry", Source: "registry.example.com/team", Mirrors: []string{"mirror.corp.com/team"},
		})
		Expect(err).To(MatchError(ContainSubstring("image mirror response has no ID")))
	})
})

var _ = Describe("Platform API image mirror cluster resolution", func() {
	var sdkClient *seaplaneclient.Clientset
	var server *ghttp.Server
	BeforeEach(func() {
		server = ghttp.NewServer()
		DeferCleanup(server.Close)
		var err error
		sdkClient, err = seaplaneclient.NewForConfig(&seaplanerest.Config{
			Host: server.URL() + "/stage", Region: "us-east-1", AccountID: "123456789012",
			AWSConfig: aws.Config{Credentials: credentials.NewStaticCredentialsProvider("test", "test", "")},
		})
		Expect(err).NotTo(HaveOccurred())
	})

	It("resolves a ready cluster by name", func() {
		server.AppendHandlers(ghttp.RespondWithJSONEncoded(http.StatusOK, map[string]any{
			"items": []map[string]any{{
				"metadata": map[string]string{"name": "cluster-1", "uid": "uid-1"},
				"status":   map[string]string{"phase": "Ready"},
			}},
		}))
		cluster, err := ResolveReadyImageMirrorCluster(context.Background(), sdkClient, "cluster-1")
		Expect(err).NotTo(HaveOccurred())
		Expect(cluster.Name).To(Equal("cluster-1"))
	})

	It("rejects a cluster that is not ready", func() {
		server.AppendHandlers(ghttp.RespondWithJSONEncoded(http.StatusOK, map[string]any{
			"items": []map[string]any{{
				"metadata": map[string]string{"name": "cluster-1", "uid": "uid-1"},
				"status":   map[string]string{"phase": "Installing"},
			}},
		}))
		_, err := ResolveReadyImageMirrorCluster(context.Background(), sdkClient, "cluster-1")
		Expect(err).To(MatchError(ContainSubstring("is not ready")))
	})

	It("propagates a missing cluster error", func() {
		server.AppendHandlers(ghttp.RespondWithJSONEncoded(http.StatusOK, map[string]any{"items": []any{}}))
		_, err := ResolveReadyImageMirrorCluster(context.Background(), sdkClient, "missing")
		Expect(err).To(MatchError(ContainSubstring("not found")))
	})
})
