// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package imagemirror

import (
	"fmt"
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

func readyClusterList() map[string]any {
	return map[string]any{"items": []map[string]any{{
		"metadata": map[string]string{"name": "cluster-1", "uid": "uid-1"},
		"status":   map[string]string{"phase": "Ready"},
	}}}
}

func newEditImageMirrorV2Command(options *EditImageMirrorOptions) *cobra.Command {
	cmd := &cobra.Command{}
	cmd.Flags().StringVar(&options.Args().Id, "id", "", "")
	cmd.Flags().StringVar(&options.Args().Type, "type", "digest", "")
	cmd.Flags().StringSliceVar(&options.Args().Mirrors, "mirrors", []string{}, "")
	ocm.AddClusterFlag(cmd)
	return cmd
}

func setEditClusterFlag(cmd *cobra.Command, cluster string) {
	Expect(cmd.Flag("cluster").Value.Set(cluster)).To(Succeed())
}

var _ = Describe("Edit Platform API image mirror", func() {
	It("replaces the mirrors list for an existing ID", func() {
		r, server := test.NewSeaplaneTestRuntime()
		server.AppendHandlers(
			ghttp.RespondWithJSONEncoded(http.StatusOK, readyClusterList()),
			ghttp.CombineHandlers(
				ghttp.VerifyRequest("PATCH", "/api/v0/clusters/cluster-1/image_mirrors/corp-registry"),
				ghttp.RespondWithJSONEncoded(http.StatusOK, map[string]any{
					"id": "corp-registry", "type": "digest", "source": "registry.example.com/team",
					"mirrors": []string{"backup.corp.com/team"},
				}),
			),
		)
		var messages []string
		r.Reporter = &reportertest.FakeLogger{InfoFn: func(format string, args ...any) {
			messages = append(messages, fmt.Sprintf(format, args...))
		}}
		options := NewEditImageMirrorOptions()
		cmd := newEditImageMirrorV2Command(options)
		options.Args().Id = "corp-registry"
		options.Args().Mirrors = []string{"backup.corp.com/team"}
		setEditClusterFlag(cmd, "cluster-1")

		Expect(editImageMirrorV2(cmd, nil, r, options)).To(Succeed())
		output := strings.Join(messages, "\n")
		Expect(output).To(ContainSubstring("Image mirror 'corp-registry' has been updated on cluster 'cluster-1'"))
		Expect(output).To(ContainSubstring("Updated mirrors: [backup.corp.com/team]"))
	})

	It("accepts the mirror ID as a positional argument", func() {
		r, server := test.NewSeaplaneTestRuntime()
		server.AppendHandlers(
			ghttp.RespondWithJSONEncoded(http.StatusOK, readyClusterList()),
			ghttp.CombineHandlers(
				ghttp.VerifyRequest("PATCH", "/api/v0/clusters/cluster-1/image_mirrors/positional-id"),
				ghttp.RespondWithJSONEncoded(http.StatusOK, map[string]any{
					"id": "positional-id", "type": "digest", "source": "registry.example.com/team",
					"mirrors": []string{"backup.corp.com/team"},
				}),
			),
		)
		options := NewEditImageMirrorOptions()
		cmd := newEditImageMirrorV2Command(options)
		options.Args().Mirrors = []string{"backup.corp.com/team"}
		setEditClusterFlag(cmd, "cluster-1")

		Expect(editImageMirrorV2(cmd, []string{"positional-id"}, r, options)).To(Succeed())
	})

	It("requires an image mirror ID", func() {
		r, server := test.NewSeaplaneTestRuntime()
		options := NewEditImageMirrorOptions()
		cmd := newEditImageMirrorV2Command(options)
		options.Args().Mirrors = []string{"backup.corp.com/team"}
		setEditClusterFlag(cmd, "cluster-1")

		err := editImageMirrorV2(cmd, nil, r, options)
		Expect(err).To(MatchError(ContainSubstring("image mirror ID is required")))
		Expect(server.ReceivedRequests()).To(BeEmpty())
	})

	It("requires at least one mirror", func() {
		r, server := test.NewSeaplaneTestRuntime()
		options := NewEditImageMirrorOptions()
		cmd := newEditImageMirrorV2Command(options)
		options.Args().Id = "corp-registry"
		setEditClusterFlag(cmd, "cluster-1")

		err := editImageMirrorV2(cmd, nil, r, options)
		Expect(err).To(MatchError("at least one mirror registry must be specified"))
		Expect(server.ReceivedRequests()).To(BeEmpty())
	})

	It("rejects unsupported types before calling the API", func() {
		r, server := test.NewSeaplaneTestRuntime()
		options := NewEditImageMirrorOptions()
		cmd := newEditImageMirrorV2Command(options)
		options.Args().Id = "corp-registry"
		options.Args().Type = "tag"
		options.Args().Mirrors = []string{"backup.corp.com/team"}
		setEditClusterFlag(cmd, "cluster-1")

		err := editImageMirrorV2(cmd, nil, r, options)
		Expect(err).To(MatchError(`type must be 'digest' if specified`))
		Expect(server.ReceivedRequests()).To(BeEmpty())
	})

	It("rejects an invalid cluster key", func() {
		r, server := test.NewSeaplaneTestRuntime()
		ocm.SetClusterKey("bad/key")
		options := NewEditImageMirrorOptions()
		cmd := newEditImageMirrorV2Command(options)
		options.Args().Id = "corp-registry"
		options.Args().Mirrors = []string{"backup.corp.com/team"}

		err := editImageMirrorV2(cmd, nil, r, options)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("isn't valid"))
		Expect(server.ReceivedRequests()).To(BeEmpty())
	})

	It("returns a cluster not-found error", func() {
		r, server := test.NewSeaplaneTestRuntime()
		server.AppendHandlers(ghttp.RespondWithJSONEncoded(http.StatusOK, map[string]any{"items": []any{}}))
		options := NewEditImageMirrorOptions()
		cmd := newEditImageMirrorV2Command(options)
		options.Args().Id = "corp-registry"
		options.Args().Mirrors = []string{"backup.corp.com/team"}
		setEditClusterFlag(cmd, "missing")

		err := editImageMirrorV2(cmd, nil, r, options)
		Expect(err).To(MatchError(ContainSubstring("not found")))
	})

	It("returns a not-ready cluster error", func() {
		r, server := test.NewSeaplaneTestRuntime()
		server.AppendHandlers(ghttp.RespondWithJSONEncoded(http.StatusOK, map[string]any{
			"items": []map[string]any{{
				"metadata": map[string]string{"name": "cluster-1", "uid": "uid-1"},
				"status":   map[string]string{"phase": "Installing"},
			}},
		}))
		options := NewEditImageMirrorOptions()
		cmd := newEditImageMirrorV2Command(options)
		options.Args().Id = "corp-registry"
		options.Args().Mirrors = []string{"backup.corp.com/team"}
		setEditClusterFlag(cmd, "cluster-1")

		err := editImageMirrorV2(cmd, nil, r, options)
		Expect(err).To(MatchError(ContainSubstring("is not ready")))
	})

	It("returns a not-found error from the API", func() {
		r, server := test.NewSeaplaneTestRuntime()
		server.AppendHandlers(
			ghttp.RespondWithJSONEncoded(http.StatusOK, readyClusterList()),
			ghttp.RespondWithJSONEncoded(http.StatusNotFound, map[string]any{
				"kind": "Status", "apiVersion": "v1", "status": "Failure",
				"message": "IMAGE-MIRROR-NOTFOUND-001: Image mirror not found", "reason": "NotFound", "code": http.StatusNotFound,
			}),
		)
		options := NewEditImageMirrorOptions()
		cmd := newEditImageMirrorV2Command(options)
		options.Args().Id = "missing"
		options.Args().Mirrors = []string{"backup.corp.com/team"}
		setEditClusterFlag(cmd, "cluster-1")

		err := editImageMirrorV2(cmd, nil, r, options)
		Expect(err).To(MatchError(ContainSubstring("Image mirror not found")))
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

		options := NewEditImageMirrorOptions()
		cmd := newEditImageMirrorV2Command(options)
		options.Args().Id = "corp-registry"
		options.Args().Type = "tag"
		options.Args().Mirrors = []string{"backup.corp.com/team"}
		setEditClusterFlag(cmd, "cluster-1")

		runV2(cmd, nil, options)
		Expect(exitCode).To(Equal(1))
		Expect(reported).To(ContainSubstring("type must be 'digest' if specified"))
	})
})
