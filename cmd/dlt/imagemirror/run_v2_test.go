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

func readyDeleteClusterList() map[string]any {
	return map[string]any{"items": []map[string]any{{
		"metadata": map[string]string{"name": "cluster-1", "uid": "uid-1"},
		"status":   map[string]string{"phase": "Ready"},
	}}}
}

func newDeleteImageMirrorV2Command(options *DeleteImageMirrorOptions) *cobra.Command {
	cmd := &cobra.Command{}
	cmd.Flags().StringVar(&options.Args().Id, "id", "", "")
	cmd.Flags().BoolVarP(&options.Args().Yes, "yes", "y", false, "")
	ocm.AddClusterFlag(cmd)
	return cmd
}

func setDeleteClusterFlag(cmd *cobra.Command, cluster string) {
	Expect(cmd.Flag("cluster").Value.Set(cluster)).To(Succeed())
}

var _ = Describe("Delete Platform API image mirror", func() {
	It("deletes an image mirror by ID", func() {
		r, server := test.NewSeaplaneTestRuntime()
		server.AppendHandlers(
			ghttp.RespondWithJSONEncoded(http.StatusOK, readyDeleteClusterList()),
			ghttp.CombineHandlers(
				ghttp.VerifyRequest("DELETE", "/api/v0/clusters/cluster-1/image_mirrors/corp-registry"),
				ghttp.RespondWith(http.StatusNoContent, nil),
			),
		)
		var messages []string
		r.Reporter = &reportertest.FakeLogger{InfoFn: func(format string, args ...any) {
			messages = append(messages, fmt.Sprintf(format, args...))
		}}
		options := NewDeleteImageMirrorOptions()
		cmd := newDeleteImageMirrorV2Command(options)
		options.Args().Id = "corp-registry"
		options.Args().Yes = true
		setDeleteClusterFlag(cmd, "cluster-1")

		Expect(deleteImageMirrorV2(cmd, nil, r, options)).To(Succeed())
		Expect(strings.Join(messages, "\n")).To(
			ContainSubstring("Image mirror 'corp-registry' has been deleted from cluster 'cluster-1'"))
	})

	It("accepts the mirror ID as a positional argument", func() {
		r, server := test.NewSeaplaneTestRuntime()
		server.AppendHandlers(
			ghttp.RespondWithJSONEncoded(http.StatusOK, readyDeleteClusterList()),
			ghttp.CombineHandlers(
				ghttp.VerifyRequest("DELETE", "/api/v0/clusters/cluster-1/image_mirrors/positional-id"),
				ghttp.RespondWith(http.StatusNoContent, nil),
			),
		)
		options := NewDeleteImageMirrorOptions()
		cmd := newDeleteImageMirrorV2Command(options)
		options.Args().Yes = true
		setDeleteClusterFlag(cmd, "cluster-1")

		Expect(deleteImageMirrorV2(cmd, []string{"positional-id"}, r, options)).To(Succeed())
	})

	It("requires an image mirror ID", func() {
		r, server := test.NewSeaplaneTestRuntime()
		options := NewDeleteImageMirrorOptions()
		cmd := newDeleteImageMirrorV2Command(options)
		setDeleteClusterFlag(cmd, "cluster-1")

		err := deleteImageMirrorV2(cmd, nil, r, options)
		Expect(err).To(MatchError(ContainSubstring("image mirror ID is required")))
		Expect(server.ReceivedRequests()).To(BeEmpty())
	})

	It("rejects an invalid cluster key", func() {
		r, server := test.NewSeaplaneTestRuntime()
		ocm.SetClusterKey("bad/key")
		options := NewDeleteImageMirrorOptions()
		cmd := newDeleteImageMirrorV2Command(options)
		options.Args().Id = "corp-registry"
		options.Args().Yes = true

		err := deleteImageMirrorV2(cmd, nil, r, options)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("isn't valid"))
		Expect(server.ReceivedRequests()).To(BeEmpty())
	})

	It("returns a cluster not-found error", func() {
		r, server := test.NewSeaplaneTestRuntime()
		server.AppendHandlers(ghttp.RespondWithJSONEncoded(http.StatusOK, map[string]any{"items": []any{}}))
		options := NewDeleteImageMirrorOptions()
		cmd := newDeleteImageMirrorV2Command(options)
		options.Args().Id = "corp-registry"
		options.Args().Yes = true
		setDeleteClusterFlag(cmd, "missing")

		err := deleteImageMirrorV2(cmd, nil, r, options)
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
		options := NewDeleteImageMirrorOptions()
		cmd := newDeleteImageMirrorV2Command(options)
		options.Args().Id = "corp-registry"
		options.Args().Yes = true
		setDeleteClusterFlag(cmd, "cluster-1")

		err := deleteImageMirrorV2(cmd, nil, r, options)
		Expect(err).To(MatchError(ContainSubstring("is not ready")))
	})

	It("returns a not-found error from the API", func() {
		r, server := test.NewSeaplaneTestRuntime()
		server.AppendHandlers(
			ghttp.RespondWithJSONEncoded(http.StatusOK, readyDeleteClusterList()),
			ghttp.RespondWithJSONEncoded(http.StatusNotFound, map[string]any{
				"kind": "Status", "apiVersion": "v1", "status": "Failure",
				"message": "IMAGE-MIRROR-NOTFOUND-001: Image mirror not found", "reason": "NotFound", "code": http.StatusNotFound,
			}),
		)
		options := NewDeleteImageMirrorOptions()
		cmd := newDeleteImageMirrorV2Command(options)
		options.Args().Id = "missing"
		options.Args().Yes = true
		setDeleteClusterFlag(cmd, "cluster-1")

		err := deleteImageMirrorV2(cmd, nil, r, options)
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

		options := NewDeleteImageMirrorOptions()
		cmd := newDeleteImageMirrorV2Command(options)
		setDeleteClusterFlag(cmd, "cluster-1")

		runV2(cmd, nil, options)
		Expect(exitCode).To(Equal(1))
		Expect(reported).To(ContainSubstring("image mirror ID is required"))
	})
})
