// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package imagemirrors

import (
	"bytes"
	"fmt"
	"net/http"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/ghttp"
	"github.com/spf13/cobra"

	"github.com/openshift/rosa/pkg/ocm"
	"github.com/openshift/rosa/pkg/output"
	"github.com/openshift/rosa/pkg/test"
	reportertest "github.com/openshift/rosa/test/reporter"
)

func readyListCluster() map[string]any {
	return map[string]any{"items": []map[string]any{{
		"metadata": map[string]string{"name": "cluster-1", "uid": "uid-1"},
		"status":   map[string]string{"phase": "Ready"},
	}}}
}

func newListImageMirrorsV2Command() *cobra.Command {
	cmd := &cobra.Command{}
	ocm.AddClusterFlag(cmd)
	return cmd
}

var _ = Describe("List Platform API image mirrors", func() {
	BeforeEach(func() {
		output.SetOutput("")
		DeferCleanup(func() { output.SetOutput("") })
	})

	It("prints a table for the resolved cluster", func() {
		r, server := test.NewSeaplaneTestRuntime()
		server.AppendHandlers(
			ghttp.RespondWithJSONEncoded(http.StatusOK, readyListCluster()),
			ghttp.RespondWithJSONEncoded(http.StatusOK, map[string]any{
				"kind": "ImageMirrorList", "total": 1,
				"items": []map[string]any{{
					"id": "corp-registry", "type": "digest", "source": "registry.example.com/team",
					"mirrors": []string{"mirror.corp.com/team", "backup.corp.com/team"},
				}},
			}),
		)
		cmd := newListImageMirrorsV2Command()
		Expect(cmd.Flag("cluster").Value.Set("cluster-1")).To(Succeed())
		var buffer bytes.Buffer
		Expect(listImageMirrorsV2(cmd, r, &buffer)).To(Succeed())
		Expect(buffer.String()).To(ContainSubstring("ID"))
		Expect(buffer.String()).To(ContainSubstring("corp-registry"))
		Expect(buffer.String()).To(ContainSubstring("registry.example.com/team"))
		Expect(buffer.String()).To(ContainSubstring("mirror.corp.com/team, backup.corp.com/team"))
	})

	It("preserves structured output", func() {
		r, server := test.NewSeaplaneTestRuntime()
		server.AppendHandlers(
			ghttp.RespondWithJSONEncoded(http.StatusOK, readyListCluster()),
			ghttp.RespondWithJSONEncoded(http.StatusOK, map[string]any{
				"items": []map[string]any{{
					"id": "corp-registry", "type": "digest", "source": "registry.example.com/team",
					"mirrors": []string{"mirror.corp.com/team"},
				}},
			}),
		)
		cmd := newListImageMirrorsV2Command()
		Expect(cmd.Flag("cluster").Value.Set("cluster-1")).To(Succeed())
		output.SetOutput("json")
		var buffer bytes.Buffer
		Expect(listImageMirrorsV2(cmd, r, &buffer)).To(Succeed())
	})

	It("reports an empty cluster", func() {
		r, server := test.NewSeaplaneTestRuntime()
		server.AppendHandlers(
			ghttp.RespondWithJSONEncoded(http.StatusOK, readyListCluster()),
			ghttp.RespondWith(http.StatusOK, `{"items":[]}`, http.Header{"Content-Type": {"application/json"}}),
		)
		cmd := newListImageMirrorsV2Command()
		Expect(cmd.Flag("cluster").Value.Set("cluster-1")).To(Succeed())
		var messages []string
		r.Reporter = &reportertest.FakeLogger{InfoFn: func(format string, args ...any) {
			messages = append(messages, fmt.Sprintf(format, args...))
		}}
		var buffer bytes.Buffer
		Expect(listImageMirrorsV2(cmd, r, &buffer)).To(Succeed())
		Expect(strings.Join(messages, "\n")).To(ContainSubstring("No image mirrors found for cluster 'cluster-1'"))
	})

	It("returns API errors", func() {
		r, server := test.NewSeaplaneTestRuntime()
		server.AppendHandlers(
			ghttp.RespondWithJSONEncoded(http.StatusOK, readyListCluster()),
			ghttp.RespondWithJSONEncoded(http.StatusInternalServerError, map[string]any{
				"kind": "Status", "apiVersion": "v1", "status": "Failure",
				"message": "IMAGE-MIRROR-FAILED-001: Image mirror operation failed",
				"reason":  "InternalError", "code": http.StatusInternalServerError,
			}),
		)
		cmd := newListImageMirrorsV2Command()
		Expect(cmd.Flag("cluster").Value.Set("cluster-1")).To(Succeed())
		var buffer bytes.Buffer
		err := listImageMirrorsV2(cmd, r, &buffer)
		Expect(err).To(MatchError(ContainSubstring("failed to list image mirrors")))
		Expect(err.Error()).To(ContainSubstring("Image mirror operation failed"))
	})
})
