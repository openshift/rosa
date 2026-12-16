// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package operatorroles

import (
	"net/http"

	"go.uber.org/mock/gomock"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/ghttp"
	awsCommonValidations "github.com/openshift-online/ocm-common/pkg/aws/validations"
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

	// buildCluster builds the 4.14.0 STS cluster the policy-version specs share, with the
	// requested topology, policy flavor and offered upgrade targets.
	buildCluster := func(hostedCP bool, managedPolicies bool, availableUpgrades ...string) *cmv1.Cluster {
		return test.MockCluster(func(c *cmv1.ClusterBuilder) {
			c.State(cmv1.ClusterStateReady)
			if hostedCP {
				c.Hypershift(cmv1.NewHypershift().Enabled(true))
			}
			sts := cmv1.NewSTS().
				RoleARN("arn:aws:iam::123456789012:role/test-prefix-Installer-Role").
				OperatorRolePrefix("test-prefix").
				ManagedPolicies(managedPolicies).
				OperatorIAMRoles(
					cmv1.NewOperatorIAMRole().
						Name("ebs-cloud-credentials").
						Namespace("openshift-cluster-csi-drivers").
						RoleARN("arn:aws:iam::123456789012:role/" +
							"test-prefix-openshift-cluster-csi-drivers-ebs-cloud-credentials"),
				)
			c.AWS(cmv1.NewAWS().STS(sts))
			version := cmv1.NewVersion().ID("openshift-v4.14.0").RawID("4.14.0").ChannelGroup("stable")
			if len(availableUpgrades) > 0 {
				version = version.AvailableUpgrades(availableUpgrades...)
			}
			c.Version(version)
		})
	}

	// stsCluster is the classic, unmanaged-policies cluster most specs use.
	stsCluster := func(availableUpgrades ...string) *cmv1.Cluster {
		return buildCluster(false, false, availableUpgrades...)
	}

	// hcpCluster covers the product filter the version lookups are made under.
	hcpCluster := func(availableUpgrades ...string) *cmv1.Cluster {
		return buildCluster(true, false, availableUpgrades...)
	}

	// managedPoliciesCluster covers the branch that returns before any policy comparison.
	managedPoliciesCluster := func(availableUpgrades ...string) *cmv1.Cluster {
		return buildCluster(false, true, availableUpgrades...)
	}

	// withAutoMode drives the specs that run past the upgrade mode prompt. Both flags are
	// bound to package level variables, so they are restored once the spec ends.
	withAutoMode := func() {
		Expect(Cmd.Flags().Set("mode", interactive.ModeAuto)).To(Succeed())
		Expect(Cmd.Flags().Set("yes", "true")).To(Succeed())
		DeferCleanup(func() {
			Expect(Cmd.Flags().Set("mode", "")).To(Succeed())
			Expect(Cmd.Flags().Set("yes", "false")).To(Succeed())
			Cmd.Flags().Lookup("mode").Changed = false
			Cmd.Flags().Lookup("yes").Changed = false
		})
	}

	// appendVersionList stages one versions API response holding the given raw versions.
	appendVersionList := func(rawIDs ...string) {
		versions := make([]*cmv1.Version, 0, len(rawIDs))
		for _, rawID := range rawIDs {
			versionObj, err := cmv1.NewVersion().ID("openshift-v" + rawID).RawID(rawID).
				Enabled(true).ROSAEnabled(true).ChannelGroup("stable").Build()
			Expect(err).NotTo(HaveOccurred())
			versions = append(versions, versionObj)
		}
		t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK, test.FormatVersionList(versions)))
	}

	// appendCredRequestsAndPolicies stages the empty credential-request and operator
	// policy responses the command fetches before it compares any role version.
	appendCredRequestsAndPolicies := func() {
		t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK,
			`{"kind":"STSCredentialRequestList","page":1,"size":0,"total":0,"items":[]}`))
		t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK,
			`{"kind":"AWSSTSPolicyList","page":1,"size":0,"total":0,"items":[]}`))
	}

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

			args.upgradeVersion = "9.99.99"

			_, _, err := test.RunWithOutputCapture(runWithRuntime, t.RosaRuntime, Cmd)
			helper.ExpectErrorWithMessage(err, "expected a valid version")
			Expect(t.ApiServer.ReceivedRequests()).To(BeEmpty(),
				"an unoffered target must be rejected before any policy-version lookup")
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

		It("compares the roles against the upgrade target when the catalog is newer", func() {
			t.SetCluster("test-cluster", stsCluster("4.15.0"))

			appendCredRequestsAndPolicies()
			// The channel group already offers 4.16, which the cluster is not being
			// upgraded to; the roles must still be judged against the 4.15 target.
			appendVersionList("4.16.0", "4.15.0", "4.14.0")

			mockClient.EXPECT().IsUpgradedNeededForAccountRolePolicies("test-prefix", "4.15").
				Return(false, nil)
			mockClient.EXPECT().IsUpgradedNeededForOperatorRolePoliciesUsingPrefix(
				"test-prefix", gomock.Any(), gomock.Any(), "4.15",
				gomock.Any(), gomock.Any()).
				Return(false, nil)

			args.upgradeVersion = "4.15.0"

			_, _, err := test.RunWithOutputCapture(runWithRuntime, t.RosaRuntime, Cmd)
			Expect(err).NotTo(HaveOccurred(),
				"account roles already at the upgrade target must not block the operator roles")
		})

		It("still rejects account roles that are behind the upgrade target", func() {
			t.SetCluster("test-cluster", stsCluster("4.15.0"))

			appendCredRequestsAndPolicies()
			appendVersionList("4.16.0", "4.15.0", "4.14.0")

			mockClient.EXPECT().IsUpgradedNeededForAccountRolePolicies("test-prefix", "4.15").
				Return(true, nil)

			args.upgradeVersion = "4.15.0"

			_, _, err := test.RunWithOutputCapture(runWithRuntime, t.RosaRuntime, Cmd)
			helper.ExpectErrorWithMessage(err, "need to be upgraded before operator roles")
			Expect(err.Error()).To(ContainSubstring("rosa upgrade account-roles --prefix"))
		})

		It("keeps using the latest channel group version when --version is omitted", func() {
			t.SetCluster("test-cluster", stsCluster())

			appendVersionList("4.16.0", "4.14.0")
			appendCredRequestsAndPolicies()

			mockClient.EXPECT().IsUpgradedNeededForAccountRolePolicies("test-prefix", "4.16").
				Return(false, nil)
			mockClient.EXPECT().IsUpgradedNeededForOperatorRolePoliciesUsingPrefix(
				"test-prefix", gomock.Any(), gomock.Any(), "4.16",
				gomock.Any(), gomock.Any()).
				Return(false, nil)

			_, _, err := test.RunWithOutputCapture(runWithRuntime, t.RosaRuntime, Cmd)
			Expect(err).NotTo(HaveOccurred())
		})

		It("writes the upgrade target to the operator policies", func() {
			t.SetCluster("test-cluster", stsCluster("4.15.0"))
			withAutoMode()

			// One credential request, so the policy upgrade has a policy to write.
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK,
				`{"kind":"STSCredentialRequestList","page":1,"size":1,"total":1,"items":[`+
					`{"kind":"STSCredentialRequest","name":"ebs_cloud_credentials","operator":`+
					`{"name":"ebs-cloud-credentials","namespace":"openshift-cluster-csi-drivers"}}]}`))
			t.ApiServer.AppendHandlers(RespondWithJSON(http.StatusOK,
				`{"kind":"AWSSTSPolicyList","page":1,"size":0,"total":0,"items":[]}`))
			appendVersionList("4.16.0", "4.15.0", "4.14.0")

			mockClient.EXPECT().IsUpgradedNeededForAccountRolePolicies("test-prefix", "4.15").
				Return(false, nil)
			mockClient.EXPECT().IsUpgradedNeededForOperatorRolePoliciesUsingPrefix(
				"test-prefix", gomock.Any(), gomock.Any(), "4.15",
				gomock.Any(), gomock.Any()).
				Return(true, nil)
			mockClient.EXPECT().EnsurePolicy(gomock.Any(), gomock.Any(), "4.15",
				gomock.Any(), gomock.Any()).
				DoAndReturn(func(policyArn string, _ string, _ string,
					policyTags map[string]string, _ string) (string, error) {
					Expect(policyTags).To(HaveKeyWithValue(awsCommonValidations.OpenShiftVersion, "4.15"),
						"the policy must be tagged with the upgrade target, not the catalog latest")
					return policyArn, nil
				})

			args.upgradeVersion = "4.15.0"

			_, _, err := test.RunWithOutputCapture(runWithRuntime, t.RosaRuntime, Cmd)
			Expect(err).NotTo(HaveOccurred())
		})

		It("looks the policy version up under the hosted control plane product", func() {
			t.SetCluster("test-cluster", hcpCluster("4.15.0"))

			versionObj, err := cmv1.NewVersion().ID("openshift-v4.15.0").RawID("4.15.0").
				Enabled(true).ROSAEnabled(true).ChannelGroup("stable").Build()
			Expect(err).NotTo(HaveOccurred())
			appendCredRequestsAndPolicies()
			t.ApiServer.AppendHandlers(ghttp.CombineHandlers(
				func(_ http.ResponseWriter, request *http.Request) {
					Expect(request.URL.Query().Get("product")).To(Equal(ocm.HcpProduct),
						"expected the upgrade target to be resolved against the hosted product")
				},
				RespondWithJSON(http.StatusOK, test.FormatVersionList([]*cmv1.Version{versionObj})),
			))

			mockClient.EXPECT().IsUpgradedNeededForAccountRolePolicies("test-prefix", "4.15").
				Return(false, nil)
			mockClient.EXPECT().IsUpgradedNeededForOperatorRolePoliciesUsingPrefix(
				"test-prefix", gomock.Any(), gomock.Any(), "4.15",
				gomock.Any(), gomock.Any()).
				Return(false, nil)

			args.upgradeVersion = "4.15.0"

			_, _, err = test.RunWithOutputCapture(runWithRuntime, t.RosaRuntime, Cmd)
			Expect(err).NotTo(HaveOccurred())
		})

		It("keeps reporting that managed policies need no upgrade", func() {
			t.SetCluster("test-cluster", managedPoliciesCluster("4.15.0"))
			withAutoMode()

			appendCredRequestsAndPolicies()

			mockClient.EXPECT().ValidateOperatorRolesManagedPolicies(
				gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
				Return(nil)

			args.upgradeVersion = "4.15.0"

			stdout, _, err := test.RunWithOutputCapture(runWithRuntime, t.RosaRuntime, Cmd)
			Expect(err).NotTo(HaveOccurred())
			Expect(stdout).To(ContainSubstring("operator roles have attached managed policies"))
			Expect(t.ApiServer.ReceivedRequests()).To(HaveLen(2),
				"managed policies never compare policy versions, so no version lookup belongs here")
		})

		It("does not fail managed policies over a target the catalog does not list", func() {
			// A cluster advertises its available upgrades independently of the policy
			// version catalog, so an offered target can be missing from the catalog. The
			// managed policies branch never uses a policy version and must not start
			// failing because of one.
			t.SetCluster("test-cluster", managedPoliciesCluster("4.15.0"))
			withAutoMode()

			appendCredRequestsAndPolicies()

			mockClient.EXPECT().ValidateOperatorRolesManagedPolicies(
				gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
				Return(nil)

			args.upgradeVersion = "4.15.0"

			stdout, _, err := test.RunWithOutputCapture(runWithRuntime, t.RosaRuntime, Cmd)
			Expect(err).NotTo(HaveOccurred(),
				"an uncatalogued target must not break the managed policies path")
			Expect(stdout).To(ContainSubstring("An upgrade isn't needed"))
		})

		It("does nothing when the cluster has no available upgrades", func() {
			t.SetCluster("test-cluster", stsCluster())

			args.upgradeVersion = "4.15.0"

			_, _, err := test.RunWithOutputCapture(runWithRuntime, t.RosaRuntime, Cmd)
			Expect(err).NotTo(HaveOccurred())
			Expect(t.ApiServer.ReceivedRequests()).To(BeEmpty(),
				"a cluster without available upgrades must not trigger a policy-version lookup")
		})

		It("returns a distinct error when the target policy version is unavailable", func() {
			t.SetCluster("test-cluster", stsCluster("4.15.0"))

			appendCredRequestsAndPolicies()
			// The target is an offered upgrade, but no 4.15 policy version exists.
			appendVersionList("4.14.0")

			args.upgradeVersion = "4.15.0"

			_, _, err := test.RunWithOutputCapture(runWithRuntime, t.RosaRuntime, Cmd)
			helper.ExpectErrorWithMessage(err, "error getting policy version '4.15'")
			Expect(err.Error()).To(ContainSubstring("cluster upgrade version '4.15.0'"))
			Expect(err.Error()).NotTo(ContainSubstring("error getting latest version"),
				"a rejected policy version must not borrow the latest-version error")
		})
	})

	Context("policyVersionForUpgradeTarget", func() {
		It("returns an error when the upgrade target is not a version", func() {
			_, err := policyVersionForUpgradeTarget(t.RosaRuntime.OCMClient, "not-a-version", "", "stable")
			helper.ExpectErrorWithMessage(err, "error parsing cluster upgrade version 'not-a-version'")
			Expect(t.ApiServer.ReceivedRequests()).To(BeEmpty(),
				"an unparsable target must not reach the versions API")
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
