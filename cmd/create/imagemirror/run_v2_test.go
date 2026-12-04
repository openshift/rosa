// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package imagemirror

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/ghttp"
	"github.com/spf13/cobra"

	"github.com/openshift/rosa/pkg/ocm"
	"github.com/openshift/rosa/pkg/rosa"
	"github.com/openshift/rosa/pkg/test"
	reportertest "github.com/openshift/rosa/test/reporter"
)

func newCreateImageMirrorV2Command(options *CreateImageMirrorOptions) *cobra.Command {
	cmd := &cobra.Command{}
	cmd.Flags().StringVar(&options.Args().Id, "id", "", "")
	cmd.Flags().StringVar(&options.Args().Type, "type", "digest", "")
	cmd.Flags().StringVar(&options.Args().Source, "source", "", "")
	cmd.Flags().StringSliceVar(&options.Args().Mirrors, "mirrors", []string{}, "")
	ocm.AddClusterFlag(cmd)
	return cmd
}

func readyClusterList() map[string]any {
	return map[string]any{"items": []map[string]any{{
		"metadata": map[string]string{"name": "cluster-1", "uid": "uid-1"},
		"status":   map[string]string{"phase": "Ready"},
	}}}
}

func fakeInfoLogger() (*reportertest.FakeLogger, *[]string) {
	var messages []string
	logger := &reportertest.FakeLogger{InfoFn: func(format string, args ...any) {
		messages = append(messages, fmt.Sprintf(format, args...))
	}}
	return logger, &messages
}

func setClusterFlag(cmd *cobra.Command, cluster string) {
	Expect(cmd.Flag("cluster").Value.Set(cluster)).To(Succeed())
}

var _ = Describe("Create Platform API image mirror", func() {
	It("creates an image mirror with an explicit ID", func() {
		r, server := test.NewSeaplaneTestRuntime()
		server.AppendHandlers(
			ghttp.RespondWithJSONEncoded(http.StatusOK, readyClusterList()),
			ghttp.CombineHandlers(
				ghttp.VerifyRequest("POST", "/api/v0/clusters/cluster-1/image_mirrors"),
				ghttp.VerifyJSON(`{"id":"corp-registry","type":"digest",`+
					`"source":"registry.example.com/team","mirrors":["mirror.corp.com/team"]}`),
				ghttp.RespondWithJSONEncoded(http.StatusCreated, map[string]any{
					"id": "corp-registry", "type": "digest", "source": "registry.example.com/team",
					"mirrors": []string{"mirror.corp.com/team"},
				}),
			),
		)
		logger, messages := fakeInfoLogger()
		r.Reporter = logger
		options := NewCreateImageMirrorOptions()
		cmd := newCreateImageMirrorV2Command(options)
		options.Args().Id = "corp-registry"
		options.Args().Source = "registry.example.com/team"
		options.Args().Mirrors = []string{"mirror.corp.com/team"}
		setClusterFlag(cmd, "cluster-1")

		Expect(createImageMirrorV2(cmd, r, options)).To(Succeed())
		output := strings.Join(*messages, "\n")
		Expect(output).To(ContainSubstring("Image mirror with ID 'corp-registry' has been created on cluster 'cluster-1'"))
		Expect(output).To(ContainSubstring("Source: registry.example.com/team"))
	})

	It("generates an ID when --id is omitted", func() {
		r, server := test.NewSeaplaneTestRuntime()
		server.AppendHandlers(
			ghttp.RespondWithJSONEncoded(http.StatusOK, readyClusterList()),
			func(w http.ResponseWriter, req *http.Request) {
				body, err := io.ReadAll(req.Body)
				Expect(err).NotTo(HaveOccurred())
				var payload map[string]any
				Expect(json.Unmarshal(body, &payload)).To(Succeed())
				id, _ := payload["id"].(string)
				Expect(id).To(MatchRegexp(`^image-mirror-[a-z0-9]+$`))
				ghttp.RespondWithJSONEncoded(http.StatusCreated, map[string]any{
					"id": id, "type": "digest", "source": "registry.example.com/team",
					"mirrors": []string{"mirror.corp.com/team"},
				})(w, req)
			},
		)
		options := NewCreateImageMirrorOptions()
		cmd := newCreateImageMirrorV2Command(options)
		options.Args().Source = "registry.example.com/team"
		options.Args().Mirrors = []string{"mirror.corp.com/team"}
		setClusterFlag(cmd, "cluster-1")

		Expect(createImageMirrorV2(cmd, r, options)).To(Succeed())
	})

	It("rejects unsupported types before calling the API", func() {
		r, server := test.NewSeaplaneTestRuntime()
		options := NewCreateImageMirrorOptions()
		cmd := newCreateImageMirrorV2Command(options)
		options.Args().Type = "tag"
		options.Args().Source = "registry.example.com/team"
		options.Args().Mirrors = []string{"mirror.corp.com/team"}
		setClusterFlag(cmd, "cluster-1")

		err := createImageMirrorV2(cmd, r, options)
		Expect(err).To(MatchError(`type must be 'digest' if specified`))
		Expect(server.ReceivedRequests()).To(BeEmpty())
	})

	It("returns API validation details", func() {
		r, server := test.NewSeaplaneTestRuntime()
		server.AppendHandlers(
			ghttp.RespondWithJSONEncoded(http.StatusOK, readyClusterList()),
			ghttp.RespondWithJSONEncoded(http.StatusUnprocessableEntity, map[string]any{
				"kind": "Status", "apiVersion": "v1", "status": "Failure",
				"message": "IMAGE-MIRROR-VALIDATION-001: Invalid image mirror",
				"reason":  "Invalid", "code": http.StatusUnprocessableEntity,
				"details": map[string]any{"causes": []map[string]any{{
					"reason": "FieldValueInvalid", "field": "source",
					"message": "must be a canonical registry/repository reference",
				}}},
			}),
		)
		options := NewCreateImageMirrorOptions()
		cmd := newCreateImageMirrorV2Command(options)
		options.Args().Source = "invalid"
		options.Args().Mirrors = []string{"mirror.corp.com/team"}
		setClusterFlag(cmd, "cluster-1")

		err := createImageMirrorV2(cmd, r, options)
		Expect(err).To(MatchError(ContainSubstring("Invalid image mirror")))
		Expect(err.Error()).To(ContainSubstring("source: must be a canonical registry/repository reference"))
	})

	It("does not create a mirror on a non-ready cluster", func() {
		r, server := test.NewSeaplaneTestRuntime()
		server.AppendHandlers(ghttp.RespondWithJSONEncoded(http.StatusOK, map[string]any{
			"items": []map[string]any{{
				"metadata": map[string]string{"name": "cluster-1", "uid": "uid-1"},
				"status":   map[string]string{"phase": "Installing"},
			}},
		}))
		options := NewCreateImageMirrorOptions()
		cmd := newCreateImageMirrorV2Command(options)
		options.Args().Source = "registry.example.com/team"
		options.Args().Mirrors = []string{"mirror.corp.com/team"}
		setClusterFlag(cmd, "cluster-1")

		err := createImageMirrorV2(cmd, r, options)
		Expect(err).To(MatchError(ContainSubstring("is not ready")))
		Expect(server.ReceivedRequests()).To(HaveLen(1))
	})

	It("rejects an invalid cluster key", func() {
		r, server := test.NewSeaplaneTestRuntime()
		ocm.SetClusterKey("bad/key")
		options := NewCreateImageMirrorOptions()
		cmd := newCreateImageMirrorV2Command(options)
		options.Args().Source = "registry.example.com/team"
		options.Args().Mirrors = []string{"mirror.corp.com/team"}

		err := createImageMirrorV2(cmd, r, options)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("isn't valid"))
		Expect(server.ReceivedRequests()).To(BeEmpty())
	})

	It("returns a not-found error when the cluster does not exist", func() {
		r, server := test.NewSeaplaneTestRuntime()
		server.AppendHandlers(ghttp.RespondWithJSONEncoded(http.StatusOK, map[string]any{"items": []any{}}))
		options := NewCreateImageMirrorOptions()
		cmd := newCreateImageMirrorV2Command(options)
		options.Args().Source = "registry.example.com/team"
		options.Args().Mirrors = []string{"mirror.corp.com/team"}
		setClusterFlag(cmd, "missing")

		err := createImageMirrorV2(cmd, r, options)
		Expect(err).To(MatchError(ContainSubstring("not found")))
	})

	It("requires at least one mirror", func() {
		r, server := test.NewSeaplaneTestRuntime()
		options := NewCreateImageMirrorOptions()
		cmd := newCreateImageMirrorV2Command(options)
		options.Args().Source = "registry.example.com/team"
		setClusterFlag(cmd, "cluster-1")

		err := createImageMirrorV2(cmd, r, options)
		Expect(err).To(MatchError("at least one mirror registry must be specified"))
		Expect(server.ReceivedRequests()).To(BeEmpty())
	})

	It("reports run errors and exits", func() {
		r, _ := test.NewSeaplaneTestRuntime()
		var reported string
		r.Reporter = &reportertest.FakeLogger{ErrorFn: func(format string, args ...any) error {
			reported = fmt.Sprintf(format, args...)
			return nil
		}}
		originalRuntime, originalExit := newSeaplaneRuntime, exitFn
		DeferCleanup(func() { newSeaplaneRuntime, exitFn = originalRuntime, originalExit })
		newSeaplaneRuntime = func() *rosa.Runtime { return r }
		exitCode := 0
		exitFn = func(code int) { exitCode = code }

		options := NewCreateImageMirrorOptions()
		cmd := newCreateImageMirrorV2Command(options)
		options.Args().Type = "tag"
		options.Args().Source = "registry.example.com/team"
		options.Args().Mirrors = []string{"mirror.corp.com/team"}
		setClusterFlag(cmd, "cluster-1")

		runV2(cmd, nil, options)
		Expect(exitCode).To(Equal(1))
		Expect(reported).To(ContainSubstring("type must be 'digest' if specified"))
	})

	It("has an optional id flag", func() {
		cmd := NewCreateImageMirrorCommand()
		Expect(cmd.Flag("id")).NotTo(BeNil())
		Expect(cmd.Flag("id").DefValue).To(BeEmpty())
		Expect(cmd.Flag("id").Usage).To(ContainSubstring("Auto-generated when omitted"))
	})
})
