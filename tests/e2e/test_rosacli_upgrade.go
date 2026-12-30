// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package e2e

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/Masterminds/semver"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	//nolint:staticcheck
	. "github.com/onsi/ginkgo/v2"
	//nolint:staticcheck
	. "github.com/onsi/gomega"
	"github.com/openshift-online/ocm-common/pkg/aws/aws_client"

	raws "github.com/openshift/rosa/pkg/aws"
	"github.com/openshift/rosa/tests/ci/labels"
	"github.com/openshift/rosa/tests/utils/config"
	"github.com/openshift/rosa/tests/utils/constants"
	"github.com/openshift/rosa/tests/utils/exec/rosacli"
	"github.com/openshift/rosa/tests/utils/handler"
	"github.com/openshift/rosa/tests/utils/helper"
	"github.com/openshift/rosa/tests/utils/log"
)

const (
	yStreamUpgradeWaitInterval = 10 * time.Second
	yStreamUpgradeWaitTimeout  = 3 * time.Minute

	upgradeInProgressRetryInterval = 30 * time.Second
	upgradeInProgressRetryTimeout  = 10 * time.Minute

	// zStreamUpgradeCompletionInterval and zStreamUpgradeCompletionTimeout bound
	// the wait for a Classic patch upgrade to land. The timeout leaves room for
	// a control plane and worker roll while staying well inside the suite
	// timeout the CI step sets, so a cluster that stalls fails this spec with
	// the target and last observed state rather than taking the whole job down
	// with it. The interval keeps the number of describe calls over that window
	// low.
	zStreamUpgradeCompletionInterval = 2 * time.Minute
	zStreamUpgradeCompletionTimeout  = 90 * time.Minute
)

// sharedVPCUpgradeOwnedBySpec67168 is why the cases that schedule their own cluster
// upgrade stand down on a y-1 shared VPC profile: case [id:67168] upgrades that same
// shared cluster for real, so a second upgrade on it is rejected or conflicts with the
// one already running. The text is shared so every one of those cases reports the same
// reason in the JUnit output of the shared VPC lane.
const sharedVPCUpgradeOwnedBySpec67168 = "Skip this case as the y-1 shared VPC profile upgrades its cluster in " +
	"case [id:67168]; a second upgrade on the same cluster conflicts with it"

func prepareYStreamUpgradeVersion(
	clusterID string,
	channelGroup string,
	clusterService rosacli.ClusterService,
	upgradeService rosacli.UpgradeService,
) (string, error) {
	preparation, err := clusterService.PrepareClusterForYStreamUpgrade(clusterID, channelGroup)
	if err != nil {
		return "", err
	}

	upgradingVersion, _, err := upgradeService.WaitForAvailableYStreamUpgrade(
		clusterID,
		preparation,
		yStreamUpgradeWaitInterval,
		yStreamUpgradeWaitTimeout,
	)
	return upgradingVersion, err
}

// prepareZStreamUpgradeVersion picks the patch target for a z-stream upgrade out
// of the upgrades the cluster currently advertises. A patch upgrade needs no
// channel change, so unlike the y-stream path this only reads: the cluster is
// already on the channel that carries the target. Having no eligible target is
// an error, because a profile that cannot upgrade within its minor provides no
// patch upgrade coverage and must not be reported as passing.
func prepareZStreamUpgradeVersion(
	clusterID string,
	clusterVersion string,
	upgradeService rosacli.UpgradeService,
) (string, error) {
	output, err := upgradeService.ListUpgrades("-c", clusterID)
	if err != nil {
		return "", err
	}

	upgradeVersionList, err := upgradeService.ReflectUpgradeVersionList(output)
	if err != nil {
		return "", err
	}

	return upgradeVersionList.FindZStreamUpgrade(clusterVersion)
}

// upgradeTargetsDiagnostic renders the cluster state an upgrade assertion is based
// on, so a failure reports the version the cluster runs, the targets advertised for
// it, what was expected and what the command actually printed, instead of only the
// substring that did not match. It returns the function Gomega calls on failure, so
// the message is built only when it is needed and command output containing a
// percent sign is never read as a format string.
func upgradeTargetsDiagnostic(
	clusterID string,
	clusterVersion string,
	advertisedTargets []string,
	expectation string,
	commandOutput string,
) func() string {
	return func() string {
		return fmt.Sprintf(
			"cluster %s runs %s with advertised upgrade targets %v, expected %s, actual command output:\n%s",
			clusterID,
			clusterVersion,
			advertisedTargets,
			expectation,
			commandOutput,
		)
	}
}

// upgradeScheduleAt returns the UTC date and time that are offset from now, formatted for
// the --schedule-date and --schedule-time flags.
func upgradeScheduleAt(offset time.Duration) (scheduledDate string, scheduledTime string) {
	scheduledAt := time.Now().UTC().Add(offset)
	return scheduledAt.Format("2006-01-02"), scheduledAt.Format("15:04")
}

var _ = Describe("Cluster Upgrade testing",
	labels.Feature.Policy,
	func() {
		defer GinkgoRecover()

		var (
			clusterID                string
			rosaClient               *rosacli.Client
			arbitraryPolicyService   rosacli.PolicyService
			clusterService           rosacli.ClusterService
			upgradeService           rosacli.UpgradeService
			ocmResourceService       rosacli.OCMResourceService
			arbitraryPoliciesToClean []string
			awsClient                *aws_client.AWSClient
			profile                  *handler.Profile
			roleUrlPrefix            = "https://console.aws.amazon.com/iam/home?#/roles/"
			accountRoles             []string
			operatorRoles            []string
		)
		const versionTagName = "rosa_openshift_version"

		BeforeEach(func() {

			arbitraryPoliciesToClean = []string{}

			By("Get the cluster")
			clusterID = config.GetClusterID()
			Expect(clusterID).ToNot(Equal(""), "ClusterID is required. Please export CLUSTER_ID")

			By("Init the client")
			rosaClient = rosacli.NewClient()
			arbitraryPolicyService = rosaClient.Policy
			clusterService = rosaClient.Cluster
			upgradeService = rosaClient.Upgrade
			ocmResourceService = rosaClient.OCMResource

			By("Load the profile")
			profile = handler.LoadProfileYamlFileByENV()
		})

		AfterEach(func() {
			if profile.Version == constants.YStreamPreviousVersion ||
				profile.Version == constants.ZStreamPreviousVersion {
				By("Delete cluster upgrade if there is some scheduled upgrade existed")
				output, err := upgradeService.DescribeUpgrade(clusterID)
				Expect(err).ToNot(HaveOccurred())
				if !strings.Contains(output.String(), "No scheduled upgrades for cluster") {
					// An upgrade the case waited out has already run, so only an upgrade
					// still waiting to run is cancelled here. Output the state cannot be
					// read from falls back to cancelling, which is what this cleanup did
					// before, so an unreadable description never leaves the rest of the
					// cleanup below unrun.
					upgradeState := ""
					upgradeDescription, describeErr := upgradeService.ReflectUpgradeDescription(output)
					if describeErr != nil {
						log.Logger.Warnf("Could not read the upgrade state of cluster %s: %v",
							clusterID, describeErr)
					} else {
						upgradeState = upgradeDescription.UpgradeState
					}

					if describeErr != nil || rosacli.IsCancellableUpgradeState(upgradeState) {
						output, err = upgradeService.DeleteUpgrade("-c", clusterID, "-y")
						Expect(err).ToNot(HaveOccurred())
						Expect(output.String()).To(ContainSubstring(
							"Successfully canceled scheduled upgrade on cluster '%s'", clusterID))
					} else {
						log.Logger.Infof(
							"Leaving the upgrade of cluster %s in state %q alone, it is no longer cancellable",
							clusterID, upgradeState)
					}
				}

			}

			By("Clean remaining resources")
			err := rosaClient.CleanResources(clusterID)
			Expect(err).ToNot(HaveOccurred())

			By("Delete arbitrary policies")
			if len(arbitraryPoliciesToClean) > 0 {
				for _, policyArn := range arbitraryPoliciesToClean {
					err = awsClient.DeletePolicy(policyArn)
					Expect(err).To(BeNil())
				}
			}
		})

		It("to upgrade roles/operator-roles and cluster - [id:73731]", labels.Critical, labels.Runtime.Upgrade, func() {
			By("Skip if the profile is the y-1 shared VPC one, whose cluster case [id:67168] upgrades")
			if profile.Version == constants.YStreamPreviousVersion && profile.ClusterConfig.SharedVPC {
				Skip(sharedVPCUpgradeOwnedBySpec67168)
			}

			By("Skip if the cluster is non-sts")
			isHostedCP, err := clusterService.IsHostedCPCluster(clusterID)
			Expect(err).To(BeNil())
			IsSTS, err := clusterService.IsSTSCluster(clusterID)
			Expect(err).To(BeNil())
			if !isHostedCP && !IsSTS {
				Skip("Skip this case as it doesn't supports on not-sts clusters")
			}
			By("Check the cluster version and compare with the profile to decide if skip this case")
			jsonData, err := clusterService.GetJSONClusterDescription(clusterID)
			Expect(err).To(BeNil())
			clusterVersion := jsonData.DigString("version", "raw_id")

			// The profile decides which upgrade this case covers: y-1 profiles upgrade
			// across the minor, z-1 profiles upgrade to a later patch of the same minor.
			// The patch upgrade is covered on Classic only, which is where it is the
			// supported customer path.
			isZStreamUpgrade := profile.Version == constants.ZStreamPreviousVersion
			if profile.Version != constants.YStreamPreviousVersion && !isZStreamUpgrade {
				Skip("Skip this case as the version defined in profile is not y-1 or z-1 for upgrading testing")
			}
			if isZStreamUpgrade && isHostedCP {
				Skip("Skip this case as the z-stream upgrade coverage is defined for classic clusters")
			}

			By("Prepare arbitrary policies for testing")
			awsClient, err = aws_client.CreateAWSClient("", "")
			Expect(err).To(BeNil())
			statement := map[string]interface{}{
				"Effect":   "Allow",
				"Action":   "*",
				"Resource": "*",
			}
			for i := 0; i < 2; i++ {
				arn, err := awsClient.CreatePolicy(
					fmt.Sprintf("ocmqe-arpolicy-%s-%d", helper.GenerateRandomString(3), i),
					statement,
				)
				Expect(err).To(BeNil())
				arbitraryPoliciesToClean = append(arbitraryPoliciesToClean, arn)
			}

			By("Get operator-roles policies arns")
			var operatorRolePolicies []string
			output, err := clusterService.DescribeCluster(clusterID)
			Expect(err).To(BeNil())
			clusterDetail, err := clusterService.ReflectClusterDescription(output)
			Expect(err).To(BeNil())
			operatorRolesArns := clusterDetail.OperatorIAMRoles

			for _, rolearn := range operatorRolesArns {
				_, roleName, err := helper.ParseRoleARN(rolearn)
				Expect(err).To(BeNil())
				policies, err := awsClient.ListAttachedRolePolicies(roleName)
				Expect(err).To(BeNil())
				operatorRolePolicies = append(operatorRolePolicies, *policies[0].PolicyArn)
			}
			_, operatorRoleName1, err := helper.ParseRoleARN(operatorRolesArns[2])
			Expect(err).To(BeNil())
			operatorRolePoliciesMap1 := make(map[string][]string)
			operatorRolePoliciesMap1[operatorRoleName1] = arbitraryPoliciesToClean[0:2]

			By("Attach policies to operator-roles")
			for roleName, policyArns := range operatorRolePoliciesMap1 {
				out, err := arbitraryPolicyService.AttachPolicy(roleName, policyArns, "--mode", "auto")
				Expect(err).To(BeNil())
				defer func() {
					By("Detach policies")
					for roleName, policyArns := range operatorRolePoliciesMap1 {
						out, err := arbitraryPolicyService.DetachPolicy(roleName, policyArns, "--mode", "auto")
						Expect(err).To(BeNil())
						for _, policyArn := range policyArns {
							Expect(out.String()).To(ContainSubstring("Detached policy '%s' from role '%s'", policyArn, roleName))
						}
					}
				}()
				for _, policyArn := range policyArns {
					Expect(out.String()).To(ContainSubstring("Attached policy '%s' to role '%s(%s)'",
						policyArn, roleName, roleUrlPrefix+roleName))
				}
			}

			_, operatorRoleName2, err := helper.ParseRoleARN(operatorRolesArns[4])
			Expect(err).To(BeNil())
			operatorRolePoliciesMap2 := make(map[string][]string)
			operatorRolePoliciesMap2[operatorRoleName2] = append(
				operatorRolePoliciesMap2[operatorRolesArns[4]],
				arbitraryPoliciesToClean[1],
			)

			for roleName, policyArns := range operatorRolePoliciesMap2 {
				out, err := arbitraryPolicyService.AttachPolicy(roleName, policyArns, "--mode", "auto")
				Expect(err).To(BeNil())
				defer func() {
					By("Detach policies")
					for roleName, policyArns := range operatorRolePoliciesMap2 {
						out, err := arbitraryPolicyService.DetachPolicy(roleName, policyArns, "--mode", "auto")
						Expect(err).To(BeNil())
						for _, policyArn := range policyArns {
							Expect(out.String()).To(ContainSubstring("Detached policy '%s' from role '%s'", policyArn, roleName))
						}
					}
				}()
				for _, policyArn := range policyArns {
					Expect(out.String()).To(ContainSubstring("Attached policy '%s' to role '%s(%s)'",
						policyArn, roleName, roleUrlPrefix+roleName))
				}

			}

			By("Get account-roles arns for testing")
			supportRoleARN := clusterDetail.SupportRoleARN
			_, supportRoleName, err := helper.ParseRoleARN(supportRoleARN)
			Expect(err).To(BeNil())

			accountRolePoliciesMap := make(map[string][]string)
			accountRolePoliciesMap[supportRoleName] = arbitraryPoliciesToClean[0:2]

			By("Attach policies to account-roles")
			for roleName, policyArns := range accountRolePoliciesMap {
				out, err := arbitraryPolicyService.AttachPolicy(roleName, policyArns, "--mode", "auto")
				Expect(err).To(BeNil())
				defer func() {
					By("Detach policies")
					for roleName, policyArns := range accountRolePoliciesMap {
						out, err := arbitraryPolicyService.DetachPolicy(roleName, policyArns, "--mode", "auto")
						Expect(err).To(BeNil())
						for _, policyArn := range policyArns {
							Expect(out.String()).To(ContainSubstring("Detached policy '%s' from role '%s'", policyArn, roleName))
						}
					}
				}()
				for _, policyArn := range policyArns {
					Expect(out.String()).To(ContainSubstring("Attached policy '%s' to role '%s(%s)'",
						policyArn, roleName, roleUrlPrefix+roleName))
				}

			}
			By("Prepare the cluster upgrade target")
			var upgradingVersion string
			if isZStreamUpgrade {
				upgradingVersion, err = prepareZStreamUpgradeVersion(
					clusterID,
					clusterVersion,
					upgradeService,
				)
			} else {
				upgradingVersion, err = prepareYStreamUpgradeVersion(
					clusterID,
					profile.ChannelGroup,
					clusterService,
					upgradeService,
				)
			}
			Expect(err).ToNot(HaveOccurred())
			Expect(upgradingVersion).ToNot(BeEmpty(),
				"no upgrade target was selected for cluster %s running %s", clusterID, clusterVersion)

			By("Upgrade roles in auto mode")
			ocmResourceService := rosaClient.OCMResource
			_, err = ocmResourceService.UpgradeRoles(
				"-c", clusterID,
				"--mode", "auto",
				"--cluster-version", upgradingVersion,
				"-y",
			)
			Expect(err).To(BeNil())

			By("Check the arbitrary policies has no change")
			for _, policyArn := range arbitraryPoliciesToClean {
				policy, err := awsClient.GetIAMPolicy(policyArn)
				Expect(err).To(BeNil())
				Expect(len(policy.Tags)).To(Equal(0))
			}
			isHosted, err := clusterService.IsHostedCPCluster(clusterID)
			Expect(err).ToNot(HaveOccurred())
			if !isHosted {
				By("Update the all operator policies tags to low version")
				tagName := "rosa_openshift_version"
				clusterMajorVersion := helper.SplitMajorVersion(clusterVersion)
				keysToUntag := []string{tagName}

				for _, operatorRoleArn := range operatorRolePolicies {
					err = awsClient.UntagPolicy(operatorRoleArn, keysToUntag)
					Expect(err).To(BeNil())
				}
				tags := map[string]string{tagName: clusterMajorVersion}
				for _, operatorRoleArn := range operatorRolePolicies {
					err = awsClient.TagPolicy(operatorRoleArn, tags)
					Expect(err).To(BeNil())
				}
				By("Upgrade operator-roles in auto mode")
				_, err = ocmResourceService.UpgradeOperatorRoles(
					"-c", clusterID,
					"--mode", "auto",
					"--version", upgradingVersion,
					"-y",
				)
				Expect(err).To(BeNil())

				By("Check th arbitrary policies has no change")
				for _, policyArn := range arbitraryPoliciesToClean {
					policy, err := awsClient.GetIAMPolicy(policyArn)
					Expect(err).To(BeNil())
					Expect(len(policy.Tags)).To(Equal(0))
				}
			}
			By("Update cluster with --dry-run")
			output, err = upgradeService.UpgradeRetryingWhileUpdateInProgress(
				upgradeInProgressRetryInterval,
				upgradeInProgressRetryTimeout,
				"-c", clusterID,
				"--version", upgradingVersion,
				"--mode", "auto",
				"--dry-run",
				"-y",
			)

			Expect(err).To(BeNil())
			Expect(output.String()).To(ContainSubstring("should succeed. Please wait 1 to 2 minutes"))
			time.Sleep(3 * time.Minute)

			By("Update cluster")
			// The y-stream profile can only be used to upgrade its cluster once and is
			// shared with the case that upgrades without arbitrary policies attached,
			// so that path still stops at a scheduled upgrade.
			// TODO: wait for the upgrade to finish on the y-stream profiles too, and
			// check `rosa describe/list upgrade` there, once each of those two cases
			// has a profile of its own.

			output, err = upgradeService.UpgradeRetryingWhileUpdateInProgress(
				upgradeInProgressRetryInterval,
				upgradeInProgressRetryTimeout,
				"-c", clusterID,
				"--version", upgradingVersion,
				"--mode", "auto",
				"-y",
			)

			Expect(err).To(BeNil())
			Expect(output.String()).To(ContainSubstring("Upgrade successfully scheduled for cluster"))
			if !isHosted {
				Expect(output.String()).To(ContainSubstring("are compatible with upgrade"))
				Expect(output.String()).To(ContainSubstring("are already up-to-date"))
			}

			if isZStreamUpgrade {
				// Scheduling alone does not show that the cluster can take the patch
				// upgrade, so the z-stream profile waits for the cluster to run the
				// target version and come back ready.
				By("Wait for the cluster to complete the upgrade")
				err = clusterService.WaitForClusterUpgradeCompleted(
					clusterID,
					upgradingVersion,
					zStreamUpgradeCompletionInterval,
					zStreamUpgradeCompletionTimeout,
				)
				Expect(err).ToNot(HaveOccurred())
			}
		})

		It("to upgrade NON-STS rosa cluster across Y stream - [id:37499]", labels.Critical, labels.Runtime.Upgrade, func() {
			By("Check the cluster version and compare with the profile to decide if skip this case")
			if profile.Version != constants.YStreamPreviousVersion || profile.ClusterConfig.STS {
				Skip("Skip this case as the version defined in profile is not y-1 for non-sts cluster upgrading testing")
			}

			By("Prepare cluster for y-stream upgrade target discovery")
			upgradingVersion, err := prepareYStreamUpgradeVersion(
				clusterID,
				profile.ChannelGroup,
				clusterService,
				upgradeService,
			)
			Expect(err).ToNot(HaveOccurred())

			By("Upgrade cluster")
			scheduledDate, scheduledTime := upgradeScheduleAt(200 * time.Minute)
			output, err := upgradeService.UpgradeRetryingWhileUpdateInProgress(
				upgradeInProgressRetryInterval,
				upgradeInProgressRetryTimeout,
				"-c", clusterID,
				"--version", upgradingVersion,
				"--schedule-date", scheduledDate,
				"--schedule-time", scheduledTime,
				"-y",
			)
			Expect(err).To(BeNil())
			Expect(output.String()).To(ContainSubstring("Upgrade successfully scheduled for cluster"))

			By("Check upgrade state")
			err = upgradeService.WaitForUpgradeToState(clusterID, constants.Scheduled, 4)
			Expect(err).To(BeNil())
		})

		It("to upgrade shared VPC cluster across Y stream - [id:67168]", labels.High, labels.Runtime.Upgrade, func() {
			By("Check the cluster version and whether it is a shared VPC cluster to decide if skip this case")
			if profile.Version == constants.YStreamPreviousVersion && profile.ClusterConfig.SharedVPC {
				By("Prepare cluster for y-stream upgrade target discovery")
				upgradingVersion, err := prepareYStreamUpgradeVersion(
					clusterID,
					profile.ChannelGroup,
					clusterService,
					upgradeService,
				)
				Expect(err).ToNot(HaveOccurred())

				By("Update cluster with --dry-run")
				output, err := upgradeService.UpgradeRetryingWhileUpdateInProgress(
					upgradeInProgressRetryInterval,
					upgradeInProgressRetryTimeout,
					"-c", clusterID,
					"--version", upgradingVersion,
					"--mode", "auto",
					"--dry-run",
					"-y",
				)
				Expect(err).To(BeNil())
				Expect(output.String()).To(ContainSubstring("should succeed. Please wait 1 to 2 minutes"))
				time.Sleep(3 * time.Minute)

				By("Upgrade cluster")
				scheduledDate, scheduledTime := upgradeScheduleAt(10 * time.Minute)

				output, err = upgradeService.Upgrade(
					"-c", clusterID,
					"--version", upgradingVersion,
					"--schedule-date", scheduledDate,
					"--schedule-time", scheduledTime,
					"-m", "auto",
					"-y",
				)
				Expect(err).To(BeNil())
				Expect(output.String()).To(ContainSubstring("Upgrade successfully scheduled for cluster"))

				By("Check upgrade state")
				err = upgradeService.WaitForUpgradeToState(clusterID, constants.Scheduled, 4)
				Expect(err).To(BeNil())
				err = upgradeService.WaitForUpgradeToState(clusterID, constants.Started, 70)
				Expect(err).To(BeNil())
			} else {
				Skip("Skip this case as it is not y-1 for shared VPC cluster upgrading testing")
			}
		})

		It("to upgrade wide AMI roles with the managed policies in auto mode - [id:57444]",
			labels.Critical, labels.Runtime.Upgrade, func() {
				By("Check the cluster version and compare with the profile to decide if skip this case")
				if !profile.ClusterConfig.STS || profile.Version != constants.YStreamPreviousVersion {
					Skip("Skip this case as the version defined in profile is not y-1 or non-sts cluster for " +
						"upgrading testing")
				}

				clusterHandler, err := handler.NewClusterHandlerFromFilesystem(rosaClient, profile)
				Expect(err).To(BeNil())
				resourcesHandler := clusterHandler.GetResourcesHandler()

				By("Prepare cluster for y-stream upgrade target discovery")
				upgradingVersion, err := prepareYStreamUpgradeVersion(
					clusterID,
					profile.ChannelGroup,
					clusterService,
					upgradeService,
				)
				Expect(err).ToNot(HaveOccurred())

				By("Upgrade wide AMI roles in auto mode")

				if profile.ClusterConfig.HCP {
					By("upgrade HCP cluster wide AMI roles in auto mode")
					output1, err := ocmResourceService.UpgradeRoles(
						"-c", clusterID,
						"--cluster-version", upgradingVersion,
						"--mode", "auto",
						"-y",
					)
					Expect(err).To(BeNil())
					Expect(output1.String()).To(ContainSubstring("Account roles with the prefix '%s' have attached "+
						"managed policies.", resourcesHandler.GetAccountRolesPrefix()))
					Expect(output1.String()).To(ContainSubstring("Cluster '%s' operator roles have attached managed "+
						"policies. An upgrade isn't needed", resourcesHandler.GetOperatorRolesPrefix()))
				} else {
					classicUpgradingMajorVersion := helper.SplitMajorVersion(upgradingVersion)

					By("get account roles and operator roles from cluster description")
					description, err := clusterService.DescribeClusterAndReflect(clusterID)
					Expect(err).ToNot(HaveOccurred())

					_, installerRoleName, err := helper.ParseRoleARN(description.STSRoleArn)
					Expect(err).To(BeNil())
					_, supportRoleName, err := helper.ParseRoleARN(description.SupportRoleARN)
					Expect(err).To(BeNil())

					accountRoles = append(accountRoles, installerRoleName)
					accountRoles = append(accountRoles, supportRoleName)

					for _, i := range description.InstanceIAMRoles {
						for _, v := range i {
							_, accountRoleName, err := helper.ParseRoleARN(v)
							Expect(err).To(BeNil())
							accountRoles = append(accountRoles, accountRoleName)
						}
					}

					for _, v := range description.OperatorIAMRoles {
						_, operatorRoleName, err := helper.ParseRoleARN(v)
						Expect(err).To(BeNil())
						operatorRoles = append(operatorRoles, operatorRoleName)
					}

					awsClient, err = aws_client.CreateAWSClient("", "")
					Expect(err).To(BeNil())

					By("upgrade STS Classic cluster wide AMI roles in auto mode")
					output, err := ocmResourceService.UpgradeRoles(
						"-c", clusterID,
						"--cluster-version", upgradingVersion,
						"--mode", "auto",
						"-y",
					)
					Expect(err).To(BeNil())
					Expect(output.String()).To(ContainSubstring("Ensuring account role/policies compatibility for " +
						"upgrade"))
					Expect(output.String()).To(SatisfyAny(
						ContainSubstring("Starting to upgrade the policies"),
						ContainSubstring("are already up-to-date"),
					))
					Expect(output.String()).To(ContainSubstring("Ensuring operator role/policies compatibility for" +
						" upgrade"))
					if strings.Contains(output.String(), "Starting to upgrade the policies") {
						for _, accountRoleName := range accountRoles {
							accountRolePolicyArns, err := awsClient.ListRoleAttachedPolicies(accountRoleName)
							Expect(err).To(BeNil())
							Expect(output.String()).To(ContainSubstring("Upgraded policy with ARN '%s' to version '%s'",
								*accountRolePolicyArns[0].PolicyArn, classicUpgradingMajorVersion))
						}
						for _, operatorRoleName := range operatorRoles {
							operatorRolePolicyArns, err := awsClient.ListRoleAttachedPolicies(operatorRoleName)
							Expect(err).To(BeNil())
							Expect(output.String()).To(ContainSubstring("Upgraded policy with ARN '%s' to version '%s'",
								*operatorRolePolicyArns[0].PolicyArn, classicUpgradingMajorVersion))
						}
					}
				}
			})
		It("to upgrade wide AMI roles with the managed policies in manual mode - [id:75445]",
			labels.Critical, labels.Runtime.Upgrade, func() {
				By("Check the cluster version and compare with the profile to decide if skip this case")
				if !profile.ClusterConfig.STS || profile.Version != constants.YStreamPreviousVersion {
					Skip("Skip this case as the version defined in profile is not y-1 or non-sts cluster for " +
						"upgrading testing")
				}

				clusterHandler, err := handler.NewClusterHandlerFromFilesystem(rosaClient, profile)
				Expect(err).To(BeNil())
				resourcesHandler := clusterHandler.GetResourcesHandler()

				By("Prepare cluster for y-stream upgrade target discovery")
				upgradingVersion, err := prepareYStreamUpgradeVersion(
					clusterID,
					profile.ChannelGroup,
					clusterService,
					upgradeService,
				)
				Expect(err).ToNot(HaveOccurred())

				By("Upgrade wide AMI roles in manual mode")
				tmpDir, err := os.MkdirTemp("", "rosa-upgrade-manual-*")
				Expect(err).To(BeNil())
				defer func() {
					cleanupErr := os.RemoveAll(tmpDir)
					Expect(cleanupErr).ToNot(HaveOccurred())
				}()
				originalDir := rosaClient.Runner.GetDir()
				rosaClient.Runner.SetDir(tmpDir)
				defer rosaClient.Runner.SetDir(originalDir)

				if profile.ClusterConfig.HCP {
					By("upgrade HCP cluster wide AMI roles in manual mode")
					output1, err := ocmResourceService.UpgradeRoles(
						"-c", clusterID,
						"--cluster-version", upgradingVersion,
						"--mode", "manual",
						"-y",
					)
					Expect(err).To(BeNil())
					Expect(output1.String()).To(ContainSubstring("Account roles with the prefix '%s' have attached "+
						"managed policies.", resourcesHandler.GetAccountRolesPrefix()))
					Expect(output1.String()).To(ContainSubstring("Cluster '%s' operator roles have attached managed "+
						"policies. An upgrade isn't needed", resourcesHandler.GetOperatorRolesPrefix()))
				} else {
					By("upgrade STS Classic cluster wide AMI roles in manual mode")
					output2, err := ocmResourceService.UpgradeRoles(
						"-c", clusterID,
						"--cluster-version", upgradingVersion,
						"--mode", "manual",
						"-y",
					)
					Expect(err).To(BeNil())
					Expect(output2.String()).To(ContainSubstring("Ensuring account role/policies compatibility " +
						"for upgrade"))

					commands := helper.ExtractCommandsToCreateAWSResources(output2)
					for _, command := range commands {
						info := "INFO: Ensuring operator role/policies compatibility for upgrade"
						if strings.Contains(command, info) {
							index := strings.Index(command, info)
							cmd1 := strings.Fields(command[:index])
							cmd2 := strings.Fields(command[index+len(info):])

							_, err := rosaClient.Runner.RunCMD(cmd1)
							Expect(err).To(BeNil())

							_, err = rosaClient.Runner.RunCMD(cmd2)
							Expect(err).To(BeNil())
						} else {
							cmd := strings.Split(command, " ")
							if len(cmd) > 0 && cmd[len(cmd)-1] == "" {
								cmd = cmd[:len(cmd)-1]
							}
							_, err := rosaClient.Runner.RunCMD(cmd)
							Expect(err).To(BeNil())
						}
					}

					By("Check final result from aws")
					output, err := clusterService.DescribeCluster(clusterID)
					Expect(err).To(BeNil())
					CD, err := clusterService.ReflectClusterDescription(output)
					Expect(err).To(BeNil())

					var accRoles []string
					accRoles = append(accRoles, CD.STSRoleArn)
					accRoles = append(accRoles, CD.SupportRoleARN)
					accRoles = append(accRoles, CD.InstanceIAMRoles[0]["Control plane"])
					accRoles = append(accRoles, CD.InstanceIAMRoles[1]["Worker"])

					operatorRoles := CD.OperatorIAMRoles

					awsClient, err = aws_client.CreateAWSClient("", "")
					Expect(err).To(BeNil())

					By("Check account role version")
					// The roles are upgraded to the cluster's own upgrade target, so the expected
					// policy version comes from that target and not from the newest version in
					// the catalog, which can be a newer stream than this cluster is upgrading to.
					expectedPolicyVersion := helper.SplitMajorVersion(upgradingVersion)
					for _, accArn := range accRoles {
						fmt.Println("accArn: ", accArn)
						parse, err := arn.Parse(accArn)
						Expect(err).To(BeNil())
						parts := strings.Split(parse.Resource, "/")
						accRoleName := parts[len(parts)-1]
						accRole, err := awsClient.GetRole(accRoleName)
						Expect(err).To(BeNil())
						_, versionTagValue := raws.GetTagValues(accRole.Tags)
						Expect(versionTagValue).ToNot(BeEmpty(),
							"account role %q is missing the %q tag", accRoleName, versionTagName)
						Expect(versionTagValue).To(Equal(expectedPolicyVersion),
							"account role %q has an unexpected %q tag", accRoleName, versionTagName)
					}

					By("Check operator role version")
					// The operator policies only have to be compatible with the upgrade target, not
					// pinned to it: where setup pre-creates the operator roles by prefix, `rosa
					// create operator-roles` takes no version and tags their policies with the
					// channel group's latest policy version, which `rosa upgrade roles` then
					// correctly leaves alone as already up to date.
					expectedPolicySemVer, err := semver.NewVersion(expectedPolicyVersion)
					Expect(err).ToNot(HaveOccurred(),
						"upgrade target %q is not a valid version", expectedPolicyVersion)
					for _, opArn := range operatorRoles {
						parse, err := arn.Parse(opArn)
						Expect(err).To(BeNil())
						parts := strings.Split(parse.Resource, "/")
						opRoleName := parts[len(parts)-1]
						opPolicy, err := awsClient.ListAttachedRolePolicies(opRoleName)
						Expect(err).To(BeNil())
						policyArn := *opPolicy[0].PolicyArn
						policy, err := awsClient.GetIAMPolicy(policyArn)
						Expect(err).To(BeNil())
						for _, tag := range policy.Tags {
							if *tag.Key == versionTagName {
								tagSemVer, err := semver.NewVersion(*tag.Value)
								Expect(err).ToNot(HaveOccurred(),
									"operator policy %q has an unparsable %q tag %q",
									policyArn, versionTagName, *tag.Value)
								Expect(tagSemVer.Compare(expectedPolicySemVer)).To(BeNumerically(">=", 0),
									"operator policy %q has %q tag %q, older than the upgrade target minor %q",
									policyArn, versionTagName, *tag.Value, expectedPolicyVersion)
							}
						}
					}
				}
			})
	})

var _ = Describe("Describe/List rosa upgrade",
	labels.Feature.Cluster, func() {
		defer GinkgoRecover()
		var (
			rosaClient     *rosacli.Client
			clusterService rosacli.ClusterService
			upgradeService rosacli.UpgradeService
			clusterID      string
			clusterConfig  *config.ClusterConfig
			err            error
		)

		BeforeEach(func() {
			By("Get the cluster")
			clusterID = config.GetClusterID()
			Expect(clusterID).ToNot(Equal(""), "ClusterID is required. Please export CLUSTER_ID")

			By("Init the client")
			rosaClient = rosacli.NewClient()
			clusterService = rosaClient.Cluster
			upgradeService = rosaClient.Upgrade

			By("Load the profile")
			clusterConfig, err = config.ParseClusterProfile()
			Expect(err).ToNot(HaveOccurred())
		})

		AfterEach(func() {
			// Every case of this suite that schedules an upgrade stands down on a y-1
			// shared VPC cluster, because case [id:67168] owns that cluster's upgrade, so
			// a cancellation here would hit the upgrade it started, which is rejected.
			if clusterConfig.Version.VersionRequirement == constants.YStreamPreviousVersion &&
				!clusterConfig.SharedVPC {
				By("Delete cluster upgrade")
				_, err := upgradeService.DeleteUpgrade("-c", clusterID, "-y")
				Expect(err).ToNot(HaveOccurred())
			}

			By("Clean remaining resources")
			err := rosaClient.CleanResources(clusterID)
			Expect(err).ToNot(HaveOccurred())
		})

		It("to list/describe rosa upgrade via ROSA CLI - [id:57094]",
			labels.High, labels.Runtime.Day2, labels.Runtime.Upgrade, labels.FedRAMP,
			func() {
				// The cluster config records the profile the cluster was created from:
				// VersionRequirement is the profile version and SharedVPC its shared VPC
				// setting, so this is the condition case [id:67168] checks on the profile.
				By("Skip if the profile is the y-1 shared VPC one, whose cluster case [id:67168] upgrades")
				if clusterConfig.Version.VersionRequirement == constants.YStreamPreviousVersion &&
					clusterConfig.SharedVPC {
					Skip(sharedVPCUpgradeOwnedBySpec67168)
				}

				By("Check the help message of 'rosa describe upgrade -h'")
				output, err := upgradeService.DescribeUpgrade(clusterID, "-h")
				Expect(err).To(BeNil())
				Expect(output.String()).To(ContainSubstring("rosa describe upgrade [flags]"))
				Expect(output.String()).To(ContainSubstring("-c, --cluster"))
				Expect(output.String()).To(ContainSubstring("--machinepool"))
				Expect(output.String()).To(ContainSubstring("-y, --yes"))

				if clusterConfig.Version.VersionRequirement == constants.YStreamPreviousVersion {
					By("Prepare cluster for y-stream upgrade target discovery")
					upgradingVersion, err := prepareYStreamUpgradeVersion(
						clusterID,
						clusterConfig.Version.ChannelGroup,
						clusterService,
						upgradeService,
					)
					Expect(err).ToNot(HaveOccurred())

					By("Upgrade cluster and check list/describe upgrade")
					if clusterConfig.Sts {
						By("Update cluster with --dry-run")
						output, err := upgradeService.UpgradeRetryingWhileUpdateInProgress(
							upgradeInProgressRetryInterval,
							upgradeInProgressRetryTimeout,
							"-c", clusterID,
							"--version", upgradingVersion,
							"--mode", "auto",
							"--dry-run",
							"-y",
						)
						Expect(err).To(BeNil())
						Expect(output.String()).To(ContainSubstring("should succeed. Please wait 1 to 2 minutes"))
						time.Sleep(3 * time.Minute)
					}

					By("Upgrade cluster")
					scheduledDate, scheduledTime := upgradeScheduleAt(20 * time.Minute)
					upgradeFlags := []string{
						"-c", clusterID,
						"--version", upgradingVersion,
						"--schedule-date", scheduledDate,
						"--schedule-time", scheduledTime,
					}
					if clusterConfig.Sts {
						upgradeFlags = append(upgradeFlags, "-m", "auto")
					}
					output, err = upgradeService.UpgradeRetryingWhileUpdateInProgress(
						upgradeInProgressRetryInterval,
						upgradeInProgressRetryTimeout,
						append(upgradeFlags, "-y")...,
					)
					Expect(err).To(BeNil())
					Expect(output.String()).NotTo(ContainSubstring("There is already a scheduled upgrade"))

					time.Sleep(2 * time.Minute)
					By("Check list upgrade")
					out, err := upgradeService.ListUpgrades("-c", clusterID)
					Expect(err).To(BeNil())
					Expect(out.String()).To(MatchRegexp(`%s\s+recommended\s+-\s+(scheduled|started) for %s %s UTC`,
						upgradingVersion, scheduledDate, scheduledTime))

					By("Check describe upgrade")
					UD, err := upgradeService.DescribeUpgradeAndReflect(clusterID)
					Expect(err).To(BeNil())
					Expect(UD.ClusterID).To(Equal(clusterID))
					Expect(UD.NextRun).To(Equal(fmt.Sprintf("%s %s UTC", scheduledDate, scheduledTime)))
					Expect(UD.UpgradeState).To(Equal("scheduled"))

					return
				}

				// Outside the y-1 lanes the spec schedules nothing, so what
				// 'rosa list/describe upgrade' must report follows from the targets
				// advertised for the cluster. The profile version requirement does
				// not: a cluster created from the newest version is still offered a
				// newer patch once one is published in its channel.
				By("Get the upgrade targets advertised for the cluster")
				clusterVersion, advertisedTargets, err := clusterService.GetAdvertisedUpgradeTargets(clusterID)
				Expect(err).ToNot(HaveOccurred(),
					"failed to read the upgrade targets advertised for cluster %s", clusterID)
				log.Logger.Infof("Cluster %s runs %s and is advertised the upgrade targets %v",
					clusterID, clusterVersion, advertisedTargets)

				if len(advertisedTargets) == 0 {
					By("Check list upgrade reports no available upgrades")
					output, err = upgradeService.ListUpgrades("-c", clusterID)
					Expect(err).To(BeNil(), "'rosa list upgrade' failed for cluster %s", clusterID)
					Expect(output.String()).To(
						ContainSubstring("There are no available upgrades for cluster '%s'", clusterID),
						upgradeTargetsDiagnostic(clusterID, clusterVersion, advertisedTargets,
							"the no-available-upgrades message", output.String()))
					Expect(output.String()).ToNot(
						MatchRegexp(`(?m)^\s*\d+\.\d+\.\d+`),
						upgradeTargetsDiagnostic(clusterID, clusterVersion, advertisedTargets,
							"no upgrade version to be listed", output.String()))
					Expect(strings.ToLower(output.String())).ToNot(
						ContainSubstring("recommended"),
						upgradeTargetsDiagnostic(clusterID, clusterVersion, advertisedTargets,
							"no upgrade to be recommended", output.String()))
				} else {
					By("Check list upgrade reports exactly the advertised upgrade targets")
					output, err = upgradeService.ListUpgrades("-c", clusterID)
					Expect(err).To(BeNil(), "'rosa list upgrade' failed for cluster %s", clusterID)
					var upgradeVersionList rosacli.UpgradeVersionList
					upgradeVersionList, err = upgradeService.ReflectUpgradeVersionList(output)
					Expect(err).ToNot(HaveOccurred(),
						upgradeTargetsDiagnostic(clusterID, clusterVersion, advertisedTargets,
							"the listed upgrades to be parsable", output.String()))
					Expect(upgradeVersionList.Versions()).To(
						ConsistOf(advertisedTargets),
						upgradeTargetsDiagnostic(clusterID, clusterVersion, advertisedTargets,
							"the listed versions to be the advertised targets", output.String()))

					By("Check list upgrade recommends the newest advertised target")
					var requiredRecommended string
					var allowedRecommended []string
					requiredRecommended, allowedRecommended, err = rosacli.ExpectedRecommendedUpgrades(
						clusterVersion,
						advertisedTargets,
					)
					Expect(err).ToNot(HaveOccurred(),
						"failed to derive the expected recommended upgrades for cluster %s on version %s",
						clusterID, clusterVersion)
					// Asserting both directions: the newest advertised target has to
					// carry the marker, and nothing the command is not allowed to
					// recommend may carry it.
					Expect(upgradeVersionList.RecommendedVersions()).To(
						ContainElement(requiredRecommended),
						upgradeTargetsDiagnostic(clusterID, clusterVersion, advertisedTargets,
							fmt.Sprintf("version %s to be recommended", requiredRecommended), output.String()))
					Expect(upgradeVersionList.RecommendedVersions()).To(
						HaveEach(BeElementOf(allowedRecommended)),
						upgradeTargetsDiagnostic(clusterID, clusterVersion, advertisedTargets,
							fmt.Sprintf("only the versions %v to be recommended", allowedRecommended), output.String()))
				}

				By("Check describe upgrade against the advertised upgrade targets")
				output, err = upgradeService.DescribeUpgrade(clusterID)
				Expect(err).To(BeNil(),
					upgradeTargetsDiagnostic(clusterID, clusterVersion, advertisedTargets,
						"describe upgrade to succeed", output.String()))
				// The hosted and classic commands word the empty result differently.
				noScheduledUpgrade := regexp.MustCompile(
					fmt.Sprintf(`No scheduled upgrades for cluster (id )?'%s'`, regexp.QuoteMeta(clusterID)))
				if !noScheduledUpgrade.MatchString(output.String()) {
					// This spec schedules nothing, but it shares its cluster with the
					// rest of the day2 suite, so a policy another spec left behind can
					// be reported here. Such a policy still has to belong to this
					// cluster and name a version the cluster is either offered or
					// already running.
					Expect(output.String()).To(
						ContainSubstring(clusterID),
						upgradeTargetsDiagnostic(clusterID, clusterVersion, advertisedTargets,
							"the described upgrades to belong to the cluster", output.String()))
					reachableVersions := append([]string{clusterVersion}, advertisedTargets...)
					for _, describedVersion := range rosacli.DescribedUpgradeVersions(output.String()) {
						Expect(reachableVersions).To(
							ContainElement(describedVersion),
							upgradeTargetsDiagnostic(clusterID, clusterVersion, advertisedTargets,
								fmt.Sprintf("the described upgrade version %s to be advertised or current",
									describedVersion), output.String()))
					}
				}
			})

		It("List upgrades of cluster via ROSA cli will succeed - [id:38827]",
			labels.Medium, labels.Runtime.Day2, labels.FedRAMP,
			func() {
				By("Skip if the profile is the y-1 shared VPC one, whose cluster case [id:67168] upgrades")
				if clusterConfig.Version.VersionRequirement == constants.YStreamPreviousVersion &&
					clusterConfig.SharedVPC {
					Skip(sharedVPCUpgradeOwnedBySpec67168)
				}

				By("Skip testing if the cluster is not a y-1 STS classic cluster")
				if clusterConfig.Version.VersionRequirement != constants.YStreamPreviousVersion || !clusterConfig.Sts ||
					clusterConfig.Hypershift {
					Skip("Skip this case as the version defined in profile is not y-1 for sts cluster upgrade " +
						"testing")
				}

				By("Prepare cluster for y-stream upgrade target discovery")
				upgradingVersion, err := prepareYStreamUpgradeVersion(
					clusterID,
					clusterConfig.Version.ChannelGroup,
					clusterService,
					upgradeService,
				)
				Expect(err).ToNot(HaveOccurred())

				By("Check the help message of 'rosa describe upgrade -h'")
				output, err := upgradeService.ListUpgrades("-c", clusterID, "-h")
				Expect(err).To(BeNil())
				Expect(output.String()).To(ContainSubstring("rosa list upgrades [flags]"))
				Expect(output.String()).To(ContainSubstring("-c, --cluster"))
				Expect(output.String()).To(ContainSubstring("--machinepool"))
				Expect(output.String()).To(ContainSubstring("-y, --yes"))
				Expect(output.String()).To(ContainSubstring("-o, --output"))

				By("No upgrades and list the upgrades")
				output, err = upgradeService.ListUpgrades("-c", clusterID)
				Expect(err).To(BeNil())
				Expect(output.String()).To(MatchRegexp(`%s\s+recommended\s+`, upgradingVersion))

				By("Create a cluster upgrade policy")
				scheduledDate, scheduledTime := upgradeScheduleAt(30 * time.Minute)
				output, err = upgradeService.Upgrade(
					"-c", clusterID,
					"--schedule-date", scheduledDate,
					"--schedule-time", scheduledTime,
					"--version", upgradingVersion,
					"-m", "auto",
					"-y",
				)
				Expect(err).NotTo(HaveOccurred())
				Expect(output.String()).To(ContainSubstring("Upgrade successfully scheduled for cluster"))

				time.Sleep(3 * time.Minute)
				By("Run command to list the upgrade")
				output, err = upgradeService.ListUpgrades("-c", clusterID)
				Expect(err).To(BeNil())
				Expect(output.String()).To(MatchRegexp(`%s\s+recommended\s+-\s+(scheduled|started) for %s %s UTC`,
					upgradingVersion, scheduledDate, scheduledTime))

				By("Delete cluster upgrade policy")
				output, err = upgradeService.DeleteUpgrade("-c", clusterID, "-y")
				Expect(err).ToNot(HaveOccurred())
				Expect(output.String()).To(ContainSubstring("Successfully canceled scheduled upgrade on cluster "+
					"'%s'", clusterID))

				By("List cluster upgrade")
				output, err = upgradeService.ListUpgrades("-c", clusterID)
				Expect(err).To(BeNil())
				Expect(output.String()).To(MatchRegexp(`%s\s+recommended\s+`, upgradingVersion))

				By("Run command to list the upgrades without cluster set")
				output, err = upgradeService.ListUpgrades()
				Expect(err).To(HaveOccurred())
				Expect(output.String()).To(ContainSubstring("required flag(s) \"cluster\" not set"))

				By("Run command to list the upgrades invalid flag")
				output, err = upgradeService.ListUpgrades("-c", clusterID, "--interactive")
				Expect(err).To(HaveOccurred())
				Expect(output.String()).To(ContainSubstring("unknown flag: --interactive"))

			})
	})

var _ = Describe("ROSA HCP cluster upgrade",
	labels.Feature.Upgrade, func() {
		defer GinkgoRecover()
		var (
			clusterID      string
			rosaClient     *rosacli.Client
			clusterService rosacli.ClusterService
			upgradeService rosacli.UpgradeService
			profile        *handler.Profile
			yStreamVersion string
			zStreamVersion string
		)

		BeforeEach(func() {
			yStreamVersion = ""
			zStreamVersion = ""

			By("Get the cluster")
			clusterID = config.GetClusterID()
			Expect(clusterID).ToNot(Equal(""), "ClusterID is required. Please export CLUSTER_ID")

			By("Init the service")
			rosaClient = rosacli.NewClient()
			clusterService = rosaClient.Cluster
			upgradeService = rosaClient.Upgrade

			By("Load the profile")
			profile = handler.LoadProfileYamlFileByENV()

			By("Skip testing if the cluster is not a HCP cluster")
			hostedCluster, err := clusterService.IsHostedCPCluster(clusterID)
			Expect(err).ToNot(HaveOccurred())
			if !hostedCluster {
				SkipNotHosted()
			}

			By("Get cluster version")
			clusterVersionInfo, err := clusterService.GetClusterVersion(clusterID)
			Expect(err).ToNot(HaveOccurred())
			clusterVersion := clusterVersionInfo.RawID

			// Y-stream HCP lanes need the next-minor channel before available_upgrades
			// populate (same flow as classic cases after ROSAENG-61412 / #3353).
			if profile.Version == constants.YStreamPreviousVersion {
				By("Prepare cluster for y-stream upgrade target discovery")
				upgradingVersion, err := prepareYStreamUpgradeVersion(
					clusterID,
					profile.ChannelGroup,
					clusterService,
					upgradeService,
				)
				Expect(err).ToNot(HaveOccurred())
				yStreamVersion = upgradingVersion
			}

			jsonData, err := clusterService.GetJSONClusterDescription(clusterID)
			Expect(err).To(BeNil())

			var availableUpgrades []string
			if jsonData.DigObject("version", "available_upgrades") != nil {
				for _, value := range jsonData.DigObject("version", "available_upgrades").([]interface{}) {
					availableUpgrades = append(availableUpgrades, fmt.Sprint(value))
				}
			}

			By("Get cluster available upgrade versions")
			yStreamVersions, zStreamVersions, err := helper.FindUpgradeVersions(availableUpgrades, clusterVersion)
			Expect(err).To(BeNil())
			if yStreamVersion == "" && len(yStreamVersions) != 0 {
				yStreamVersion = yStreamVersions[len(yStreamVersions)-1]
			}
			if len(zStreamVersions) != 0 {
				zStreamVersion = zStreamVersions[len(zStreamVersions)-1]
			}
			log.Logger.Infof("The available y stream latest %s version:", yStreamVersions)
			log.Logger.Infof("The available z stream latest %s version:", zStreamVersions)
		})

		It("automatic upgrade for HCP cluster  - [id:64187]", labels.Critical, labels.Runtime.Upgrade, func() {
			By("List the available ugrades for cluster")
			output, err := upgradeService.ListUpgrades("-c", clusterID)
			Expect(err).To(BeNil())
			Expect(output.String()).To(ContainSubstring("%s", zStreamVersion))
			Expect(output.String()).To(ContainSubstring("%s", yStreamVersion))

			By("Describe the upgrades of the cluster which has no upgrade")
			output, err = upgradeService.DescribeUpgrade(clusterID)
			Expect(err).To(BeNil())
			Expect(output.String()).To(ContainSubstring("INFO: No scheduled upgrades for cluster '%s", clusterID))

			By("Try to upgrade the cluster with available version")
			scheduled := "20 20 * * *"
			output, err = upgradeService.Upgrade(
				"-c", clusterID,
				"--mode", "auto",
				"--schedule", scheduled,
				"-y",
			)
			defer upgradeService.DeleteUpgrade("-c", clusterID, "-y")
			Expect(err).To(BeNil())
			Expect(output.String()).To(ContainSubstring("Upgrade successfully scheduled for cluster"))

			By("Describe the upgrades of the cluster")
			upgDesResp, err := upgradeService.DescribeUpgradeAndReflect(clusterID)
			Expect(err).To(BeNil())
			Expect(upgDesResp.ClusterID).To(Equal(clusterID))
			Expect(upgDesResp.ScheduleAt).To(Equal(scheduled))
			Expect(upgDesResp.ScheduleType).To(Equal("automatic"))
			Expect(upgDesResp.EnableMinorVersionUpgrades).To(Equal("false"))
			if zStreamVersion != "" {
				By("Check upgrade state")
				err = upgradeService.WaitForUpgradeToState(clusterID, constants.Scheduled, 4)
				Expect(err).To(BeNil())
				upgDesResp, err := upgradeService.DescribeUpgradeAndReflect(clusterID)
				Expect(err).To(BeNil())
				Expect(upgDesResp.Version).To(Equal(zStreamVersion))
				Expect(upgDesResp.UpgradeState).To(Equal("scheduled"))
				Expect(upgDesResp.StateMesage).To(ContainSubstring("Upgrade scheduled"))
			} else {
				Expect(upgDesResp.Version).To(Equal(""))
				Expect(upgDesResp.UpgradeState).To(Equal("pending"))
				Expect(upgDesResp.StateMesage).To(ContainSubstring("pending scheduling"))
			}

			By("List the upgrades of the cluster")
			output, err = upgradeService.ListUpgrades("-c", clusterID)
			Expect(err).To(BeNil())
			if zStreamVersion != "" {
				Expect(output.String()).To(ContainSubstring("scheduled for %s", upgDesResp.NextRun))
			}

			By("Delete the upgrade policies")
			output, err = upgradeService.DeleteUpgrade("-c", clusterID, "-y")
			Expect(err).To(BeNil())
			Expect(output.String()).To(
				ContainSubstring("INFO: Successfully canceled scheduled upgrade on cluster '%s'",
					clusterID))
		})

		It("manual upgrade for hcp upgrade  - [id:62929]", labels.Critical, labels.Runtime.Upgrade, func() {
			// On y-1 profiles use the prepared next-minor target; do not prefer a
			// z-stream when both are advertised on the next-minor channel.
			var targetVersion string
			if profile.Version == constants.YStreamPreviousVersion {
				targetVersion = yStreamVersion
			} else {
				targetVersion = zStreamVersion
				if targetVersion == "" {
					targetVersion = yStreamVersion
				}
			}
			Expect(targetVersion).ToNot(BeEmpty())
			By("Try to upgrade the cluster with manual mode and default time ")
			output, err := upgradeService.Upgrade(
				"-c", clusterID,
				"--mode", "manual",
				"--version", targetVersion,
				"-y",
			)
			defer upgradeService.DeleteUpgrade("-c", clusterID, "-y")
			Expect(err).To(BeNil())
			Expect(output.String()).To(ContainSubstring("Upgrade successfully scheduled for cluster"))

			By("Describe the upgrades of the cluster")
			upgDesResp, err := upgradeService.DescribeUpgradeAndReflect(clusterID)
			Expect(err).To(BeNil())
			Expect(upgDesResp.ClusterID).To(Equal(clusterID))
			Expect(upgDesResp.ScheduleType).To(Equal("manual"))

			By("Check upgrade state")
			err = upgradeService.WaitForUpgradeToState(clusterID, constants.Scheduled, 4)
			Expect(err).To(BeNil())
			upgDesResp, err = upgradeService.DescribeUpgradeAndReflect(clusterID)
			Expect(err).To(BeNil())
			Expect(upgDesResp.Version).To(Equal(targetVersion))
			Expect(upgDesResp.UpgradeState).To(Equal("scheduled"))
			Expect(upgDesResp.StateMesage).To(ContainSubstring("Upgrade scheduled"))

			By("List the upgrades of the cluster")
			output, err = upgradeService.ListUpgrades("-c", clusterID)
			Expect(err).To(BeNil())
			Expect(output.String()).To(ContainSubstring("scheduled for %s", upgDesResp.NextRun))

			By("Delete the upgrade policies")
			output, err = upgradeService.DeleteUpgrade("-c", clusterID, "-y")
			Expect(err).To(BeNil())
			Expect(output.String()).To(
				ContainSubstring("INFO: Successfully canceled scheduled upgrade on cluster '%s'",
					clusterID))

			By("Create manual type upgrade policy with schedule information")
			scheduledDate, scheduledTime := upgradeScheduleAt(10 * time.Minute)
			output, err = upgradeService.Upgrade(
				"-c", clusterID,
				"--version", targetVersion,
				"--schedule-date", scheduledDate,
				"--schedule-time", scheduledTime,
				"--mode", "manual",
				"-y",
			)
			Expect(err).To(BeNil())
			Expect(output.String()).To(ContainSubstring("Upgrade successfully scheduled for cluster"))

			By("Describe the upgrades of the cluster")
			upgDesResp, err = upgradeService.DescribeUpgradeAndReflect(clusterID)
			Expect(err).To(BeNil())
			Expect(upgDesResp.ClusterID).To(Equal(clusterID))
			Expect(upgDesResp.NextRun).To(Equal(fmt.Sprintf("%s %s UTC", scheduledDate, scheduledTime)))
			Expect(upgDesResp.ScheduleType).To(Equal("manual"))

			By("Check upgrade state")
			err = upgradeService.WaitForUpgradeToState(clusterID, constants.Scheduled, 4)
			Expect(err).To(BeNil())
			upgDesResp, err = upgradeService.DescribeUpgradeAndReflect(clusterID)
			Expect(err).To(BeNil())
			Expect(upgDesResp.Version).To(Equal(targetVersion))
			Expect(upgDesResp.UpgradeState).To(Equal("scheduled"))
			Expect(upgDesResp.StateMesage).To(ContainSubstring("Upgrade scheduled"))

			By("Delete the upgrade policies")
			output, err = upgradeService.DeleteUpgrade("-c", clusterID, "-y")
			Expect(err).To(BeNil())
			Expect(output.String()).To(
				ContainSubstring("INFO: Successfully canceled scheduled upgrade on cluster '%s'",
					clusterID))
		})

		It("to validate role's policy when upgrade hcp cluster - [id:62161]",
			labels.Medium, labels.Runtime.Upgrade,
			func() {
				By("update operator-roles for hcp cluster")
				ocmResourceService := rosaClient.OCMResource
				output, err := ocmResourceService.UpgradeOperatorRoles(
					"--cluster", clusterID,
					"--mode", "auto",
					"-y",
				)
				Expect(err).To(BeNil())
				Expect(output.String()).To(ContainSubstring("operator roles have attached managed policies. " +
					"An upgrade isn't needed"))

				var arbitraryPolicyService rosacli.PolicyService
				output, err = clusterService.DescribeCluster(clusterID)
				Expect(err).To(BeNil())
				CD, err := clusterService.ReflectClusterDescription(output)
				Expect(err).To(BeNil())

				awsClient, err := aws_client.CreateAWSClient("", "")
				Expect(err).To(BeNil())
				var rolePolicyMap = make(map[string]string)
				roles := []string{CD.STSRoleArn, CD.SupportRoleARN, CD.InstanceIAMRoles[0]["Worker"]}
				for _, policyArn := range roles {
					_, accountRoleName, err := helper.ParseRoleARN(policyArn)
					Expect(err).To(BeNil())
					attachedPolicy, err := awsClient.ListAttachedRolePolicies(accountRoleName)
					Expect(err).To(BeNil())
					rolePolicyMap[accountRoleName] = *attachedPolicy[0].PolicyArn
				}

				for _, policyArn := range CD.OperatorIAMRoles {
					_, operatorRoleName, err := helper.ParseRoleARN(policyArn)
					Expect(err).To(BeNil())
					attachedPolicy, err := awsClient.ListAttachedRolePolicies(operatorRoleName)
					Expect(err).To(BeNil())
					rolePolicyMap[operatorRoleName] = *attachedPolicy[0].PolicyArn
				}

				By("detach managed policies from account role and operator role and update cluster")
				arbitraryPolicyService = rosaClient.Policy
				// On y-1 profiles use the prepared next-minor target; do not prefer a
				// z-stream when both are advertised on the next-minor channel.
				var upgradeVersion string
				if profile.Version == constants.YStreamPreviousVersion {
					upgradeVersion = yStreamVersion
				} else {
					upgradeVersion = zStreamVersion
					if upgradeVersion == "" {
						upgradeVersion = yStreamVersion
					}
				}
				Expect(upgradeVersion).ToNot(BeEmpty())
				for r, p := range rolePolicyMap {
					_, err := arbitraryPolicyService.DetachPolicy(r, []string{p}, "--mode", "auto")
					Expect(err).To(BeNil())
					defer arbitraryPolicyService.AttachPolicy(r, []string{p}, "--mode", "auto")

					By("upgrade cluster with account roles which is detached managed policies")
					scheduledDate, scheduledTime := upgradeScheduleAt(10 * time.Minute)
					output, err = upgradeService.Upgrade(
						"-c", clusterID,
						"--version", upgradeVersion,
						"--schedule-date", scheduledDate,
						"--schedule-time", scheduledTime,
						"--mode", "manual",
						"-y",
					)
					Expect(err).To(HaveOccurred())
					Expect(output.String()).
						To(
							ContainSubstring(
								fmt.Sprintf("failed while validating managed policies: role"+
									" '%s' is missing the attached managed policy '%s'", r, p)))

					By("Attach the deleted managed policies")
					_, err = arbitraryPolicyService.AttachPolicy(r, []string{p}, "--mode", "auto")
					Expect(err).To(BeNil())
				}
			})
	})

var _ = Describe("Create cluster upgrade policy validation", labels.Feature.Cluster, func() {
	defer GinkgoRecover()

	var (
		clusterID      string
		rosaClient     *rosacli.Client
		clusterService rosacli.ClusterService
		upgradeService rosacli.UpgradeService
		profile        *handler.Profile
	)

	BeforeEach(func() {
		By("Get the cluster")
		clusterID = config.GetClusterID()
		Expect(clusterID).ToNot(Equal(""), "ClusterID is required. Please export CLUSTER_ID")

		By("Init the client")
		rosaClient = rosacli.NewClient()
		clusterService = rosaClient.Cluster
		upgradeService = rosaClient.Upgrade

		By("Load the profile")
		profile = handler.LoadProfileYamlFileByENV()
	})

	AfterEach(func() {
		By("Clean the cluster")
		rosaClient.CleanResources(clusterID)
	})

	It("Validation for creating upgrade policy via ROSA cli will work - [id:38829]",
		labels.Medium, labels.Runtime.Day2, labels.FedRAMP,
		func() {
			defer func() {
				_, err := upgradeService.DeleteUpgrade("-c", clusterID, "-y")
				Expect(err).ToNot(HaveOccurred())
			}()

			By("Skip testing if the cluster is not a y-1 classic cluster")
			if profile.Version != constants.YStreamPreviousVersion || profile.ClusterConfig.HCP {
				Skip("Skip this case as the version defined in profile is not y-1 for classic cluster upgrade " +
					"testing")
			}

			scheduledDate, scheduledTime := upgradeScheduleAt(50 * time.Minute)

			By("Prepare cluster for y-stream upgrade target discovery")
			upgradingVersion, err := prepareYStreamUpgradeVersion(
				clusterID,
				profile.ChannelGroup,
				clusterService,
				upgradeService,
			)
			Expect(err).ToNot(HaveOccurred())

			if profile.ClusterConfig.STS {
				By("Upgrade cluster with invalid version")
				output, err := upgradeService.Upgrade(
					"-c", clusterID,
					"--version", "4.6.9",
					"-m", "auto",
					"-y",
				)
				Expect(err).To(HaveOccurred())
				Expect(output.String()).To(ContainSubstring("Expected a valid version to upgrade cluster to"))

				By("Upgrade the cluster with invalid schedule-date")
				output, err = upgradeService.Upgrade(
					"-c", clusterID,
					"--schedule-date", "73293028",
					"--schedule-time", scheduledTime,
					"--version", upgradingVersion,
					"-m", "auto",
					"-y",
				)
				Expect(err).To(HaveOccurred())
				Expect(output.String()).To(ContainSubstring("schedule date should use the format 'yyyy-mm-dd'"))

				By("Upgrade the cluster with passed schedule-date")
				output, err = upgradeService.Upgrade(
					"-c", clusterID,
					"--schedule-date", "2016-01-01 ",
					"--schedule-time", scheduledTime,
					"--version", upgradingVersion,
					"-m", "auto",
					"-y",
				)
				Expect(err).To(HaveOccurred())
				Expect(output.String()).To(ContainSubstring("Cannot set upgrade to start earlier than 5 minutes from now"))

				By("Upgrade the cluster with invalid schedule-time")
				output, err = upgradeService.Upgrade(
					"-c", clusterID,
					"--schedule-date", scheduledDate,
					"--schedule-time", "123:876",
					"--version", upgradingVersion,
					"-m", "auto",
					"-y",
				)
				Expect(err).To(HaveOccurred())
				Expect(output.String()).To(ContainSubstring("Schedule time should use the format 'HH:mm'"))

				By("Run command to upgrade cluster without cluster set")
				output, err = upgradeService.Upgrade()
				Expect(err).To(HaveOccurred())
				Expect(output.String()).To(ContainSubstring("required flag(s) \"cluster\" not set"))

				By("Run invalid command to upgrade cluster")
				output, err = upgradeService.Upgrade(
					"-c", clusterID,
					"y",
				)
				Expect(err).To(HaveOccurred())
				Expect(output.String()).To(ContainSubstring("unknown command \"y\" for \"rosa upgrade cluster\""))

				By("Schedule upgrade again to the cluster")
				output, err = upgradeService.Upgrade(
					"-c", clusterID,
					"--schedule-date", scheduledDate,
					"--schedule-time", scheduledTime,
					"--version", upgradingVersion,
					"-m", "auto",
					"-y",
				)
				Expect(err).NotTo(HaveOccurred())
				Expect(output.String()).To(ContainSubstring("Upgrade successfully scheduled for cluster"))

				output, err = upgradeService.Upgrade(
					"-c", clusterID,
					"--schedule-date", scheduledDate,
					"--schedule-time", scheduledTime,
					"--version", upgradingVersion,
					"-m", "auto",
					"-y",
				)
				Expect(err).NotTo(HaveOccurred())
				Expect(output.String()).To(MatchRegexp("There is already a (pending|scheduled) upgrade"))
			} else {
				By("Upgrade cluster with invalid version")
				output, err := upgradeService.Upgrade(
					"-c", clusterID,
					"--version", "4.6.9",
					"-y",
				)
				Expect(err).To(HaveOccurred())
				Expect(output.String()).To(ContainSubstring("Expected a valid version to upgrade cluster to"))

				By("Upgrade the cluster with invalid schedule-date")
				output, err = upgradeService.Upgrade(
					"-c", clusterID,
					"--schedule-date", "73293028",
					"--schedule-time", scheduledTime,
					"--version", upgradingVersion,
					"-y",
				)
				Expect(err).To(HaveOccurred())
				Expect(output.String()).To(ContainSubstring("schedule date should use the format 'yyyy-mm-dd'"))

				By("Upgrade the cluster with passed schedule-date")
				output, err = upgradeService.Upgrade(
					"-c", clusterID,
					"--schedule-date", "2016-01-01 ",
					"--schedule-time", scheduledTime,
					"--version", upgradingVersion,
					"-y",
				)
				Expect(err).To(HaveOccurred())
				Expect(output.String()).To(ContainSubstring("Cannot set upgrade to start earlier than 5 minutes from now"))

				By("Upgrade the cluster with invalid schedule-time")
				output, err = upgradeService.Upgrade(
					"-c", clusterID,
					"--schedule-date", scheduledDate,
					"--schedule-time", "123:876",
					"--version", upgradingVersion,
					"-y",
				)
				Expect(err).To(HaveOccurred())
				Expect(output.String()).To(ContainSubstring("Schedule time should use the format 'HH:mm'"))

				By("Run command to upgrade cluster without cluster set")
				output, err = upgradeService.Upgrade()
				Expect(err).To(HaveOccurred())
				Expect(output.String()).To(ContainSubstring("required flag(s) \"cluster\" not set"))

				By("Run invalid command to upgrade cluster")
				output, err = upgradeService.Upgrade(
					"-c", clusterID,
					"y",
				)
				Expect(err).To(HaveOccurred())
				Expect(output.String()).To(ContainSubstring("unknown command \"y\" for \"rosa upgrade cluster\""))

				By("Schedule upgrade again to the cluster")
				output, err = upgradeService.Upgrade(
					"-c", clusterID,
					"--schedule-date", scheduledDate,
					"--schedule-time", scheduledTime,
					"--version", upgradingVersion,
					"-y",
				)
				Expect(err).NotTo(HaveOccurred())
				Expect(output.String()).To(ContainSubstring("Upgrade successfully scheduled for cluster"))

				output, err = upgradeService.Upgrade(
					"-c", clusterID,
					"--schedule-date", scheduledDate,
					"--schedule-time", scheduledTime,
					"--version", upgradingVersion,
					"-y",
				)
				Expect(err).NotTo(HaveOccurred())
				Expect(output.String()).To(MatchRegexp("There is already a (pending|scheduled) upgrade"))
			}
		})
})
