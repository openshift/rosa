// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package cluster

import (
	"context"
	"os"
	"path/filepath"

	"go.uber.org/mock/gomock"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	v1alpha1 "github.com/openshift-online/rosa-seaplane-api/api/v1alpha1/public"
	"github.com/openshift-online/rosa-seaplane-api/clientset/platform"
	"github.com/spf13/cobra"

	"github.com/openshift/rosa/pkg/clusterregistryconfig"
	"github.com/openshift/rosa/pkg/ocm"
	"github.com/openshift/rosa/pkg/rosa"
	seaplanepathbind "github.com/openshift/rosa/pkg/seaplane/pathbind"
	"github.com/openshift/rosa/pkg/test"
)

func registryEditCommand(values map[string]string) *cobra.Command {
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	previousRegistryArgs := clusterRegistryConfigArgs
	DeferCleanup(func() { clusterRegistryConfigArgs = previousRegistryArgs })
	clusterRegistryConfigArgs = clusterregistryconfig.AddClusterRegistryConfigFlags(cmd)
	for name, value := range values {
		Expect(cmd.Flags().Set(name, value)).To(Succeed())
	}
	return cmd
}

var _ = Describe("Platform API registry edits", func() {
	DescribeTable("patches only explicitly changed registry fields", func(values map[string]string, expected string) {
		cmd := registryEditCommand(values)
		handler := &seaplaneClusterUpdate{cmd: cmd}
		input := &seaplanepathbind.ClusterUpdateInput{}
		Expect(handler.PreRequest(context.Background(), test.NewTestRuntime().RosaRuntime, input)).To(Succeed())
		patch, err := handler.buildSpecPatch(input)
		Expect(err).NotTo(HaveOccurred())
		Expect(patch).To(MatchJSON(expected))
	},
		Entry("blocked list", map[string]string{"registry-config-blocked-registries": "blocked.example.com"},
			`{"spec":{"hostedCluster":{"configuration":{"image":{"registrySources":{"blockedRegistries":["blocked.example.com"]}}}}}}`),
		Entry("clear an allowed list", map[string]string{"registry-config-allowed-registries": ""},
			`{"spec":{"hostedCluster":{"configuration":{"image":{"registrySources":{"allowedRegistries":[]}}}}}}`),
		Entry("switch registry mode", map[string]string{
			"registry-config-allowed-registries": "", "registry-config-blocked-registries": "blocked.example.com",
		}, `{"spec":{"hostedCluster":{"configuration":{"image":{"registrySources":{
			"allowedRegistries":[],"blockedRegistries":["blocked.example.com"]}}}}}}`),
		Entry("clear import restrictions", map[string]string{"registry-config-allowed-registries-for-import": ""},
			`{"spec":{"hostedCluster":{"configuration":{"image":{"allowedRegistriesForImport":[]}}}}}`),
		Entry("clear the CA map", map[string]string{"registry-config-additional-trusted-ca": ""},
			`{"spec":{"registryAdditionalTrustedCA":null}}`),
	)

	It("keeps registry settings alongside other configuration edits", func() {
		cmd := registryEditCommand(map[string]string{"registry-config-insecure-registries": "internal.example.com:5000"})
		input := &seaplanepathbind.ClusterUpdateInput{}
		cmd.Flags().StringVar(&input.SchedulerProfile, "scheduler-profile", "", "")
		Expect(cmd.Flags().Set("scheduler-profile", "HighNodeUtilization")).To(Succeed())
		handler := &seaplaneClusterUpdate{cmd: cmd}
		Expect(handler.PreRequest(context.Background(), test.NewTestRuntime().RosaRuntime, input)).To(Succeed())
		patch, err := handler.buildSpecPatch(input)
		Expect(err).NotTo(HaveOccurred())
		Expect(patch).To(MatchJSON(`{"spec":{"hostedCluster":{"configuration":{
			"scheduler":{"profile":"HighNodeUtilization"},
			"image":{"registrySources":{"insecureRegistries":["internal.example.com:5000"]}}}}}}`))
	})

	It("sends registry CA file contents without constructing an image configuration", func() {
		file := filepath.Join(GinkgoT().TempDir(), "registry-ca.json")
		Expect(os.WriteFile(file, []byte(`{"internal.example.com:5000":"test certificate"}`), 0600)).To(Succeed())
		handler := &seaplaneClusterUpdate{cmd: registryEditCommand(map[string]string{
			"registry-config-additional-trusted-ca": file,
		})}
		input := &seaplanepathbind.ClusterUpdateInput{}
		Expect(handler.PreRequest(context.Background(), test.NewTestRuntime().RosaRuntime, input)).To(Succeed())
		patch, err := handler.buildSpecPatch(input)
		Expect(err).NotTo(HaveOccurred())
		Expect(patch).To(MatchJSON(`{"spec":{"registryAdditionalTrustedCA":{
			"internal.example.com:5000":"test certificate"}}}`))
	})

	DescribeTable("confirms registry changes before sending a patch", func(accept bool) {
		previousConfirm := confirmRegistryChange
		previousInput := seaplaneClusterUpdateInput
		previousKey, _ := ocm.GetClusterKey()
		DeferCleanup(func() {
			confirmRegistryChange = previousConfirm
			seaplaneClusterUpdateInput = previousInput
			ocm.SetClusterKey(previousKey)
		})
		ocm.SetClusterKey("cluster1")
		seaplaneClusterUpdateInput = seaplanepathbind.ClusterUpdateInput{}
		confirmed := false
		confirmRegistryChange = func(*rosa.Runtime) bool { confirmed = true; return accept }
		ctrl := gomock.NewController(GinkgoT())
		client, clusters := newEditClusterMocks(ctrl)
		cluster := &v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "cluster1", UID: types.UID("cluster-uid")}}
		clusters.EXPECT().List(gomock.Any(), gomock.Any()).Return(
			&v1alpha1.ClusterList{Items: []v1alpha1.Cluster{*cluster}}, nil)
		if accept {
			clusters.EXPECT().Patch(gomock.Any(), "cluster1", types.MergePatchType, gomock.Any(), platform.PatchOptions{}).
				DoAndReturn(func(_ context.Context, _ string, _ types.PatchType, body []byte,
					_ platform.PatchOptions) (*v1alpha1.Cluster, error) {
					Expect(confirmed).To(BeTrue())
					Expect(body).To(MatchJSON(`{"spec":{"hostedCluster":{"configuration":{"image":{
						"registrySources":{"blockedRegistries":["blocked.example.com"]}}}}}}`))
					return cluster, nil
				})
		}
		runtime := test.NewTestRuntime().RosaRuntime
		runtime.SeaplaneClient = client
		runSeaplaneEdit(runtime, registryEditCommand(map[string]string{
			"registry-config-blocked-registries": "blocked.example.com",
		}))
		Expect(confirmed).To(BeTrue())
	}, Entry("accepted", true), Entry("declined", false))
})
