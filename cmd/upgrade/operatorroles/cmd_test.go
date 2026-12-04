// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package operatorroles

import (
	"net/http"

	"go.uber.org/mock/gomock"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/ghttp"
	cmv1 "github.com/openshift-online/ocm-sdk-go/clustersmgmt/v1"
	. "github.com/openshift-online/ocm-sdk-go/testing"
	"github.com/spf13/cobra"

	"github.com/openshift/rosa/pkg/aws"
	"github.com/openshift/rosa/pkg/interactive"
	"github.com/openshift/rosa/pkg/ocm"
	"github.com/openshift/rosa/pkg/test"
	"github.com/openshift/rosa/tests/utils/helper"
)

var _ = Describe("Upgrade operator-roles", func() {
	var (
		t          *test.TestingRuntime
		mockClient *aws.MockClient
	)

	BeforeEach(func() {
		t = test.NewTestRuntime()
		mockClient = t.RosaRuntime.AWSClient.(*aws.MockClient)
		args.upgradeVersion = ""
		interactive.SetEnabled(false)
		interactive.SetModeKey("")
	})

	Context("runWithRuntime", func() {
		It("returns error when cluster has no operator roles", func() {
			cluster := test.MockCluster(func(c *cmv1.ClusterBuilder) {
				c.State(cmv1.ClusterStateReady)
				c.Hypershift(cmv1.NewHypershift().Enabled(true))
				c.AWS(cmv1.NewAWS().STS(
					cmv1.NewSTS().
						RoleARN("arn:aws:iam::123456789012:role/ManagedOpenShift-Installer-Role"),
				))
				c.Version(cmv1.NewVersion().ID("openshift-v4.14.0").RawID("4.14.0").
					ChannelGroup("stable"))
			})
			t.SetCluster("test-cluster", cluster)

			// GetLatestVersion calls GetVersions which hits versions API
			v := cmv1.NewVersion().ID("openshift-v4.14.0").RawID("4.14.0").
				Enabled(true).ROSAEnabled(true).ChannelGroup("stable")
			versionObj, err := v.Build()
			Expect(err).NotTo(HaveOccurred())
			t.ApiServer.AppendHandlers(ghttp.CombineHandlers(
				func(_ http.ResponseWriter, request *http.Request) {
					Expect(request.URL.Query().Get("product")).To(Equal(ocm.HcpProduct),
						"expected hosted operator-role upgrades to request product=hcp")
				},
				RespondWithJSON(http.StatusOK, test.FormatVersionList([]*cmv1.Version{versionObj})),
			))

			_, _, err = test.RunWithOutputCapture(runWithRuntime, t.RosaRuntime, Cmd)
			helper.ExpectErrorWithMessage(err, "doesn't have any operator roles")
		})

		It("returns error when account roles need upgrade first", func() {
			cluster := test.MockCluster(func(c *cmv1.ClusterBuilder) {
				c.State(cmv1.ClusterStateReady)
				c.AWS(cmv1.NewAWS().STS(
					cmv1.NewSTS().
						RoleARN("arn:aws:iam::123456789012:role/test-prefix-Installer-Role").
						OperatorRolePrefix("test-prefix").
						OperatorIAMRoles(
							cmv1.NewOperatorIAMRole().
								Name("ebs-cloud-credentials").
								Namespace("openshift-cluster-csi-drivers").
								RoleARN("arn:aws:iam::123456789012:role/test-prefix-openshift-cluster-csi-drivers-ebs-cloud-credentials"),
						),
				))
				c.Version(cmv1.NewVersion().ID("openshift-v4.14.0").RawID("4.14.0").
					ChannelGroup("stable"))
			})
			t.SetCluster("test-cluster", cluster)

			v := cmv1.NewVersion().ID("openshift-v4.14.0").RawID("4.14.0").
				Enabled(true).ROSAEnabled(true).ChannelGroup("stable")
			versionObj, err := v.Build()
			Expect(err).NotTo(HaveOccurred())
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK,
				test.FormatVersionList([]*cmv1.Version{versionObj})))

			// GetCredRequests hits /api/clusters_mgmt/v1/aws_inquiries/sts_credential_requests
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK,
				`{"kind":"STSCredentialRequestList","page":1,"size":0,"total":0,"items":[]}`))
			// GetPolicies hits /api/clusters_mgmt/v1/aws_inquiries/sts_policies
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK,
				`{"kind":"AWSSTSPolicyList","page":1,"size":0,"total":0,"items":[]}`))

			mockClient.EXPECT().IsUpgradedNeededForAccountRolePolicies("test-prefix", "4.14").
				Return(true, nil)

			_, _, err = test.RunWithOutputCapture(runWithRuntime, t.RosaRuntime, Cmd)
			helper.ExpectErrorWithMessage(err, "need to be upgraded before operator roles")
			Expect(err.Error()).To(ContainSubstring("rosa upgrade account-roles --prefix"))
		})

		It("returns no error when policies are already up-to-date", func() {
			cluster := test.MockCluster(func(c *cmv1.ClusterBuilder) {
				c.State(cmv1.ClusterStateReady)
				c.AWS(cmv1.NewAWS().STS(
					cmv1.NewSTS().
						RoleARN("arn:aws:iam::123456789012:role/test-prefix-Installer-Role").
						OperatorRolePrefix("test-prefix").
						OperatorIAMRoles(
							cmv1.NewOperatorIAMRole().
								Name("ebs-cloud-credentials").
								Namespace("openshift-cluster-csi-drivers").
								RoleARN("arn:aws:iam::123456789012:role/test-prefix-openshift-cluster-csi-drivers-ebs-cloud-credentials"),
						),
				))
				c.Version(cmv1.NewVersion().ID("openshift-v4.14.0").RawID("4.14.0").
					ChannelGroup("stable"))
			})
			t.SetCluster("test-cluster", cluster)

			v := cmv1.NewVersion().ID("openshift-v4.14.0").RawID("4.14.0").
				Enabled(true).ROSAEnabled(true).ChannelGroup("stable")
			versionObj, err := v.Build()
			Expect(err).NotTo(HaveOccurred())
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK,
				test.FormatVersionList([]*cmv1.Version{versionObj})))

			// GetCredRequests
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK,
				`{"kind":"STSCredentialRequestList","page":1,"size":0,"total":0,"items":[]}`))
			// GetPolicies
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK,
				`{"kind":"AWSSTSPolicyList","page":1,"size":0,"total":0,"items":[]}`))

			mockClient.EXPECT().IsUpgradedNeededForAccountRolePolicies("test-prefix", "4.14").
				Return(false, nil)
			mockClient.EXPECT().IsUpgradedNeededForOperatorRolePoliciesUsingPrefix(
				"test-prefix", gomock.Any(), gomock.Any(), "4.14",
				gomock.Any(), gomock.Any()).
				Return(false, nil)

			// FindMissingOperatorRolesForUpgrade hits the versions API again
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK,
				test.FormatVersionList([]*cmv1.Version{versionObj})))

			_, _, err = test.RunWithOutputCapture(runWithRuntime, t.RosaRuntime, Cmd)
			Expect(err).NotTo(HaveOccurred())
		})

		It("returns error for invalid hidden --version flag", func() {
			cluster := test.MockCluster(func(c *cmv1.ClusterBuilder) {
				c.State(cmv1.ClusterStateReady)
				c.AWS(cmv1.NewAWS().STS(
					cmv1.NewSTS().
						RoleARN("arn:aws:iam::123456789012:role/test-prefix-Installer-Role").
						OperatorRolePrefix("test-prefix").
						OperatorIAMRoles(
							cmv1.NewOperatorIAMRole().
								Name("ebs-cloud-credentials").
								Namespace("openshift-cluster-csi-drivers").
								RoleARN("arn:aws:iam::123456789012:role/test-prefix-openshift-cluster-csi-drivers-ebs-cloud-credentials"),
						),
				))
				c.Version(cmv1.NewVersion().ID("openshift-v4.14.0").RawID("4.14.0").
					ChannelGroup("stable").AvailableUpgrades("4.14.1", "4.14.2"))
			})
			t.SetCluster("test-cluster", cluster)

			v := cmv1.NewVersion().ID("openshift-v4.14.0").RawID("4.14.0").
				Enabled(true).ROSAEnabled(true).ChannelGroup("stable")
			versionObj, err := v.Build()
			Expect(err).NotTo(HaveOccurred())
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK,
				test.FormatVersionList([]*cmv1.Version{versionObj})))

			args.upgradeVersion = "9.99.99"

			_, _, err = test.RunWithOutputCapture(runWithRuntime, t.RosaRuntime, Cmd)
			helper.ExpectErrorWithMessage(err, "expected a valid version")
		})

		It("uses the cluster upgrade target for policy checks when --version is set", func() {
			cluster := clusterWithOperatorRoles("4.21.42", "4.22.22")
			t.SetCluster("test-cluster", cluster)

			// The catalog is ahead of the cluster's upgrade target: 5.0 is the newest minor,
			// but the roles must be checked against 4.22, the target the cluster is moving to.
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK,
				test.FormatVersionList(stsVersions("4.21.42", "4.22.22", "5.0.0"))))

			// GetCredRequests
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK,
				`{"kind":"STSCredentialRequestList","page":1,"size":0,"total":0,"items":[]}`))
			// GetPolicies
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK,
				`{"kind":"AWSSTSPolicyList","page":1,"size":0,"total":0,"items":[]}`))

			// Strict argument matching: the test fails if the catalog latest 5.0 is used instead.
			mockClient.EXPECT().IsUpgradedNeededForAccountRolePolicies("test-prefix", "4.22").
				Return(false, nil)
			mockClient.EXPECT().IsUpgradedNeededForOperatorRolePoliciesUsingPrefix(
				"test-prefix", gomock.Any(), gomock.Any(), "4.22",
				gomock.Any(), gomock.Any()).
				Return(false, nil)

			// FindMissingOperatorRolesForUpgrade hits the versions API again
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK,
				test.FormatVersionList(stsVersions("4.21.42", "4.22.22", "5.0.0"))))

			args.upgradeVersion = "4.22.22"

			_, _, err := test.RunWithOutputCapture(runWithRuntime, t.RosaRuntime, Cmd)
			Expect(err).NotTo(HaveOccurred())
		})

		It("keeps using the latest catalog version when --version is not set", func() {
			cluster := clusterWithOperatorRoles("4.21.42", "4.22.22")
			t.SetCluster("test-cluster", cluster)

			// Catalog latest first: GetLatestVersionWithProduct takes the head of the list.
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK,
				test.FormatVersionList(stsVersions("5.0.0", "4.22.22", "4.21.42"))))

			// GetCredRequests
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK,
				`{"kind":"STSCredentialRequestList","page":1,"size":0,"total":0,"items":[]}`))
			// GetPolicies
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK,
				`{"kind":"AWSSTSPolicyList","page":1,"size":0,"total":0,"items":[]}`))

			// No --version: the policy version must stay the newest minor in the channel group,
			// not the cluster's version and not its upgrade target.
			mockClient.EXPECT().IsUpgradedNeededForAccountRolePolicies("test-prefix", "5.0").
				Return(false, nil)
			mockClient.EXPECT().IsUpgradedNeededForOperatorRolePoliciesUsingPrefix(
				"test-prefix", gomock.Any(), gomock.Any(), "5.0",
				gomock.Any(), gomock.Any()).
				Return(false, nil)

			// FindMissingOperatorRolesForUpgrade hits the versions API again
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK,
				test.FormatVersionList(stsVersions("5.0.0", "4.22.22", "4.21.42"))))

			_, _, err := test.RunWithOutputCapture(runWithRuntime, t.RosaRuntime, Cmd)
			Expect(err).NotTo(HaveOccurred())
		})

		It("reports a distinct error when the upgrade target has no policy version", func() {
			cluster := clusterWithOperatorRoles("4.21.42", "4.22.22")
			t.SetCluster("test-cluster", cluster)

			// The target is an offered upgrade, but no matching STS-supported policy version is
			// published, so the policy-version lookup rejects it. That must not be reported as a
			// failure to get the latest version.
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK,
				test.FormatVersionList(stsVersions("4.21.42"))))

			args.upgradeVersion = "4.22.22"

			_, _, err := test.RunWithOutputCapture(runWithRuntime, t.RosaRuntime, Cmd)
			helper.ExpectErrorWithMessage(err,
				"error getting policy version for upgrade target '4.22.22'")
			Expect(err.Error()).To(ContainSubstring("A valid policy version number must be specified"))
		})

		It("still rejects account roles older than the upgrade target", func() {
			cluster := clusterWithOperatorRoles("4.21.42", "4.22.22")
			t.SetCluster("test-cluster", cluster)

			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK,
				test.FormatVersionList(stsVersions("4.21.42", "4.22.22", "5.0.0"))))

			// GetCredRequests
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK,
				`{"kind":"STSCredentialRequestList","page":1,"size":0,"total":0,"items":[]}`))
			// GetPolicies
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK,
				`{"kind":"AWSSTSPolicyList","page":1,"size":0,"total":0,"items":[]}`))

			mockClient.EXPECT().IsUpgradedNeededForAccountRolePolicies("test-prefix", "4.22").
				Return(true, nil)

			args.upgradeVersion = "4.22.22"

			_, _, err := test.RunWithOutputCapture(runWithRuntime, t.RosaRuntime, Cmd)
			helper.ExpectErrorWithMessage(err, "need to be upgraded before operator roles")
			Expect(err.Error()).To(ContainSubstring("rosa upgrade account-roles --prefix"))
		})

		It("returns error when GetLatestVersion fails", func() {
			cluster := test.MockCluster(func(c *cmv1.ClusterBuilder) {
				c.State(cmv1.ClusterStateReady)
				c.AWS(cmv1.NewAWS().STS(
					cmv1.NewSTS().
						RoleARN("arn:aws:iam::123456789012:role/test-prefix-Installer-Role").
						OperatorRolePrefix("test-prefix").
						OperatorIAMRoles(
							cmv1.NewOperatorIAMRole().
								Name("ebs-cloud-credentials").
								Namespace("openshift-cluster-csi-drivers").
								RoleARN("arn:aws:iam::123456789012:role/test-prefix-openshift-cluster-csi-drivers-ebs-cloud-credentials"),
						),
				))
				c.Version(cmv1.NewVersion().ID("openshift-v4.14.0").RawID("4.14.0").
					ChannelGroup("stable"))
			})
			t.SetCluster("test-cluster", cluster)

			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusInternalServerError,
				`{"kind":"Error","id":"500","href":"/api/clusters_mgmt/v1/errors/500","code":"CLUSTERS-MGMT-500","reason":"internal error"}`))

			_, _, err := test.RunWithOutputCapture(runWithRuntime, t.RosaRuntime, Cmd)
			helper.ExpectErrorWithMessage(err, "error getting latest version")
		})
	})

	Context("handleModeFlag", func() {
		DescribeTable("passes the mode through when the mode flag is set explicitly",
			func(mode string) {
				interactive.SetModeKey(mode)
				interactive.SetEnabled(false)
				cmd := &cobra.Command{Use: "test"}
				interactive.AddModeFlag(cmd)
				Expect(cmd.Flags().Set("mode", mode)).To(Succeed(),
					"setting the mode flag should not return an error")

				resultMode, err := handleModeFlag(cmd, mode)
				Expect(err).NotTo(HaveOccurred())
				Expect(resultMode).To(Equal(mode))
				Expect(interactive.Enabled()).To(BeFalse(),
					"interactive should stay disabled when mode flag is explicitly set")
			},
			Entry("auto", interactive.ModeAuto),
			Entry("manual", interactive.ModeManual),
		)

		It("enables interactive mode when the mode flag is not set", func() {
			interactive.SetEnabled(false)
			cmd := &cobra.Command{Use: "test"}
			interactive.AddModeFlag(cmd)

			_, _ = handleModeFlag(cmd, interactive.ModeAuto)
			Expect(interactive.Enabled()).To(BeTrue(),
				"interactive should be enabled when mode flag is not explicitly changed")
		})
	})
})

// clusterWithOperatorRoles builds a classic STS cluster on rawVersion that offers the given
// available upgrades.
func clusterWithOperatorRoles(rawVersion string, availableUpgrades ...string) *cmv1.Cluster {
	return test.MockCluster(func(c *cmv1.ClusterBuilder) {
		c.State(cmv1.ClusterStateReady)
		c.AWS(cmv1.NewAWS().STS(
			cmv1.NewSTS().
				RoleARN("arn:aws:iam::123456789012:role/test-prefix-Installer-Role").
				OperatorRolePrefix("test-prefix").
				OperatorIAMRoles(
					cmv1.NewOperatorIAMRole().
						Name("ebs-cloud-credentials").
						Namespace("openshift-cluster-csi-drivers").
						RoleARN("arn:aws:iam::123456789012:role/test-prefix-openshift-cluster-csi-drivers-ebs-cloud-credentials"),
				),
		))
		c.Version(cmv1.NewVersion().
			ID("openshift-v" + rawVersion).
			RawID(rawVersion).
			ChannelGroup("stable").
			AvailableUpgrades(availableUpgrades...))
	})
}

// stsVersions builds an enabled, ROSA-enabled stable version list from the given raw versions.
func stsVersions(rawVersions ...string) []*cmv1.Version {
	versions := make([]*cmv1.Version, 0, len(rawVersions))
	for _, rawVersion := range rawVersions {
		version, err := cmv1.NewVersion().
			ID("openshift-v" + rawVersion).
			RawID(rawVersion).
			Enabled(true).
			ROSAEnabled(true).
			ChannelGroup("stable").
			Build()
		Expect(err).NotTo(HaveOccurred(), "expected the version fixture to build")
		versions = append(versions, version)
	}
	return versions
}
