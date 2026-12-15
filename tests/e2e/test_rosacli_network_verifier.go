// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package e2e

import (
	"context"
	"fmt"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/util/wait"

	//nolint:staticcheck
	. "github.com/onsi/ginkgo/v2"
	//nolint:staticcheck
	. "github.com/onsi/gomega"
	"github.com/openshift-online/ocm-common/pkg/test/vpc_client"

	"github.com/openshift/rosa/tests/ci/labels"
	"github.com/openshift/rosa/tests/utils/config"
	"github.com/openshift/rosa/tests/utils/constants"
	"github.com/openshift/rosa/tests/utils/exec/rosacli"
	"github.com/openshift/rosa/tests/utils/handler"
	"github.com/openshift/rosa/tests/utils/helper"
	"github.com/openshift/rosa/tests/utils/log"
)

// logDiagnosticLines writes already sanitized diagnostic lines to the test
// log. Identifiers are masked and no raw CLI error text is reproduced.
func logDiagnosticLines(lines []string) {
	for _, line := range lines {
		log.Logger.Infof("%s", line)
	}
}

var _ = Describe("Network verifier",
	labels.Feature.VerifyResources,
	func() {
		defer GinkgoRecover()

		var (
			clusterID      string
			rosaClient     *rosacli.Client
			networkService rosacli.NetworkVerifierService
			clusterService rosacli.ClusterService
		)

		BeforeEach(func() {
			By("Get the cluster")
			clusterID = config.GetClusterID()
			Expect(clusterID).ToNot(Equal(""), "ClusterID is required. Please export CLUSTER_ID")

			By("Init the client")
			rosaClient = rosacli.NewClient()
			networkService = rosaClient.NetworkVerifier
			clusterService = rosaClient.Cluster
		})

		// Verify network via the rosa cli
		It("can verify network - [id:64917]",
			labels.High, labels.Runtime.Day2, labels.FedRAMP,
			func() {
				By("Get cluster description")
				output, err := clusterService.DescribeCluster(clusterID)
				Expect(err).To(BeNil())
				clusterDetail, err := clusterService.ReflectClusterDescription(output)
				Expect(err).To(BeNil())

				By("Check if non BYO VPC cluster")
				isBYOVPC, err := clusterService.IsBYOVPCCluster(clusterID)
				Expect(err).To(BeNil())
				if !isBYOVPC {
					Skip("It does't support the verification for non byo vpc cluster - cannot run this test")
				}

				By("Run network verifier vith clusterID")
				cmd := "Run the following command to wait for verification to all subnets to complete:\n" +
					"rosa verify network --watch --status-only"
				output, err = networkService.CreateNetworkVerifierWithCluster(clusterID)
				Expect(err).ToNot(HaveOccurred())
				Expect(output.String()).
					To(ContainSubstring(cmd))

				By("Get the cluster subnets")
				var subnetsNetworkInfo string
				for _, networkLine := range clusterDetail.Network {
					if value, containsKey := networkLine["Subnets"]; containsKey {
						subnetsNetworkInfo = value
						break
					}
				}
				subnets := strings.ReplaceAll(subnetsNetworkInfo, " ", "")
				region := clusterDetail.Region
				installerRoleArn := clusterDetail.STSRoleArn

				By("Check the network verifier status")
				err = wait.PollUntilContextTimeout(
					context.Background(),
					20*time.Second,
					200*time.Second,
					false,
					func(context.Context) (bool, error) {
						output, err = networkService.GetNetworkVerifierStatus(
							"--region", region,
							"--subnet-ids", subnets,
						)
						if strings.Contains(output.String(), "pending") {
							return false, err
						}
						return true, err
					})
				helper.AssertWaitPollNoErr(err, "Network verification result are not ready after 200")

				By("Check the network verifier with tags attributes")
				output, err = networkService.CreateNetworkVerifierWithCluster(clusterID,
					"--tags", "t1:v1")
				Expect(err).ToNot(HaveOccurred())

				By("Check the network verifier status")
				err = wait.PollUntilContextTimeout(
					context.Background(),
					20*time.Second,
					200*time.Second,
					false,
					func(context.Context) (bool, error) {
						output, err = networkService.GetNetworkVerifierStatus(
							"--region", region,
							"--subnet-ids", subnets,
						)
						if strings.Contains(output.String(), "pending") {
							return false, err
						}
						return true, err
					})
				helper.AssertWaitPollNoErr(err, "Network verification result are not ready after 200")

				By("Run network verifier vith subnet id")
				if installerRoleArn == "" {
					Skip("It does't support the verification with subnets for non STS cluster - cannot run this test")
				}
				output, err = networkService.CreateNetworkVerifierWithSubnets(
					"--region", region,
					"--subnet-ids", subnets,
					"--role-arn", installerRoleArn,
					"--tags", "t2:v2",
				)
				Expect(err).ToNot(HaveOccurred())
				Expect(output.String()).
					To(ContainSubstring(cmd))
				Expect(output.String()).To(ContainSubstring("pending"))

				By("Check the network verifier with hosted-cp attributes")
				output, err = networkService.CreateNetworkVerifierWithSubnets(
					"--region", region,
					"--subnet-ids", subnets,
					"--role-arn", installerRoleArn,
					"--hosted-cp",
				)
				Expect(err).ToNot(HaveOccurred())
			})

		It("validation should work well - [id:68751]",
			labels.Medium, labels.Runtime.Day2, labels.FedRAMP,
			func() {
				By("Get cluster description")
				output, err := clusterService.DescribeCluster(clusterID)
				Expect(err).To(BeNil())
				clusterDetail, err := clusterService.ReflectClusterDescription(output)
				Expect(err).To(BeNil())

				By("Get the cluster subnets")
				var subnetsNetworkInfo string
				for _, networkLine := range clusterDetail.Network {
					if value, containsKey := networkLine["Subnets"]; containsKey {
						subnetsNetworkInfo = value
						break
					}
				}
				subnets := strings.ReplaceAll(subnetsNetworkInfo, " ", "")
				region := clusterDetail.Region
				isBYOVPC, err := clusterService.IsBYOVPCCluster(clusterID)
				Expect(err).To(BeNil())

				if !isBYOVPC {
					By("Run network verifier with non BYO VPC cluster")
					output, err = networkService.CreateNetworkVerifierWithCluster(clusterID)
					Expect(err).To(HaveOccurred())
					Expect(output.String()).
						To(ContainSubstring(
							"ERR: Running the network verifier is only supported for BYO VPC clusters"))
					return
				}
				By("Run network verifier without clusterID")
				output, err = networkService.CreateNetworkVerifierWithCluster("non-existing")
				Expect(err).To(HaveOccurred())
				Expect(output.String()).
					To(ContainSubstring(
						"ERR: Failed to get cluster 'non-existing': There is no cluster with identifier or name 'non-existing'"))

				By("Run network verifier with --hosted-cp")
				output, err = networkService.CreateNetworkVerifierWithCluster(clusterID, "--hosted-cp")
				Expect(err).To(HaveOccurred())
				Expect(output.String()).
					To(ContainSubstring("ERR: '--hosted-cp' flag is not required when running the network verifier with cluster"))

				By("Check the network for cluster with invalid tags")
				output, err = networkService.CreateNetworkVerifierWithCluster(clusterID,
					"--tags", "t1=v1")
				Expect(err).To(HaveOccurred())
				Expect(output.String()).
					To(ContainSubstring(
						"ERR: invalid tag format for tag '[t1=v1]'. Expected tag format: 'key value'"))

				By("Run the network verified without role")
				output, err = networkService.CreateNetworkVerifierWithSubnets(
					"--region", region,
					"--subnet-ids", subnets,
					"--hosted-cp",
				)
				Expect(err).To(HaveOccurred())
				Expect(output.String()).To(ContainSubstring("ERR: role-arn is required"))
			})

		It("verify that network will be failed if it can't reach to cluster subnet via the rosa cli - [id:70370]",
			labels.Medium, labels.Runtime.Destructive,
			func() {
				profile := handler.LoadProfileYamlFileByENV()

				By("Skip if it is a shared-vpc cluster")
				if profile.ClusterConfig.SharedVPC {
					Skip("Skip this case as it is a shared-vpc cluster")
				}

				By("Prepare a ready byo vpc ROSA cluster")
				isBYOVPC, err := clusterService.IsBYOVPCCluster(clusterID)
				Expect(err).To(BeNil())
				if !isBYOVPC {
					By("Run network verifier with non BYO VPC cluster")
					output, err := networkService.CreateNetworkVerifierWithCluster(clusterID)
					Expect(err).To(HaveOccurred())
					Expect(output.String()).
						To(ContainSubstring(
							"ERR: Running the network verifier is only supported for BYO VPC clusters"))
					return
				}
				By("Get the cluster subnets")
				clusterDetail, err := clusterService.DescribeClusterAndReflect(clusterID)
				Expect(err).To(BeNil())

				var subnetsNetworkInfo string
				for _, networkLine := range clusterDetail.Network {
					if value, containsKey := networkLine["Subnets"]; containsKey {
						subnetsNetworkInfo = value
						break
					}
				}
				subnets := strings.ReplaceAll(subnetsNetworkInfo, " ", "")
				expectedSubnets := helper.ParseCommaSeparatedStrings(subnets)
				Expect(expectedSubnets).ToNot(BeEmpty(), "the cluster description reported no subnet")
				// The deny rule below is installed on a network ACL of the VPC this subnet
				// belongs to (ocm-common picks the VPC's first network ACL), so strictly it
				// reaches the subnets associated with that ACL. The profiles this case runs
				// under build a VPC with a single network ACL, so that set is every subnet
				// of the VPC. The case is pinned to this one subnet rather than to whichever
				// subnet happens to fail, because an unpinned assertion would accept a
				// subnet that failed for an unrelated reason and pass while the deny rule
				// reached nothing.
				subnetUnderTest := expectedSubnets[0]
				region := clusterDetail.Region

				By("Record the failed inflight checks reported before the verification is requested")
				// Freshness is decided against this baseline. Both values come from the same
				// service, so the comparison carries no clock skew, but it establishes only that
				// a check is newer than the pre-request state: see helper.CorrelationLimitationNote.
				inflightBaseline, parseErr := helper.ParseFailedInflightChecks(clusterDetail.FailedInflightChecks)
				if parseErr != nil {
					log.Logger.Infof("ocm_inflight_baseline_parse_error %v", parseErr)
				}

				By("Edit the VPC to make the subnets network can't work well")
				var vpcClient *vpc_client.VPC

				vpcClient, err = vpc_client.GenerateVPCBySubnet(subnetUnderTest, region)
				Expect(err).To(BeNil())
				err = vpcClient.AddSimplyDenyRuleToNetworkACL(443, 10)
				Expect(err).To(BeNil())
				defer vpcClient.DeleteNetworkACLRules(true, 10)

				By("Verify network with cluster id")
				output, err := networkService.CreateNetworkVerifierWithCluster(clusterID)
				Expect(err).To(BeNil())
				Expect(output.String()).
					To(ContainSubstring(
						"Run the following command to wait for verification to all subnets to complete:\n" +
							"rosa verify network --watch --status-only"))

				By("Record which subnets this request actually restarted")
				// The command reads every subnet back right after submitting the run, so this is
				// the only observation that can show a subnet leaving a terminal state. The API
				// carries no run identifier and no timestamp on a subnet result, and the CLI
				// prints neither platform nor tags for a failed subnet, so this transition is the
				// only freshness evidence available. The service does not restart every subnet of
				// a cluster; the ones it leaves alone keep a result from an earlier run.
				firstObservation := helper.ParseVerifierStatusOutput(output.String())
				progress := helper.ClassifyVerifierProgress(expectedSubnets, firstObservation, firstObservation)
				// Each rejection is reported separately, because only one of them is a
				// statement about the service: an unobserved subnet or a failed status
				// read mean the test saw nothing, not that the service did nothing.
				startClassification := helper.ClassifyVerifierStart(progress, subnetUnderTest)
				if startClassification != "" {
					logDiagnosticLines(helper.FormatVerifierDiagnostics(progress, startClassification))
				}
				Expect(startClassification).To(BeEmpty(),
					helper.ExplainClassification(startClassification))

				By("Wait for every restarted subnet to reach a terminal verification state")
				statusReadFailures := 0
				statusReadsSucceeded := 0
				completionStart := time.Now()
				err = wait.PollUntilContextTimeout(
					context.Background(),
					constants.NetworkVerifierPoll,
					constants.NetworkVerifierCompletionTimeout,
					false,
					func(context.Context) (bool, error) {
						// `--status-only` without `--watch` returns the current state of every
						// subnet. The watching variant prints a subnet only once it has left
						// pending or running, so it can never show an incomplete verification.
						statusOutput, statusErr := networkService.GetNetworkVerifierStatusNoWatch(
							"--region", region,
							"--subnet-ids", subnets,
						)
						if statusErr != nil {
							// A transient read is retried inside the budget rather than
							// ending the case on the first failure.
							statusReadFailures++
							log.Logger.Infof("verifier_status_read_failed error_class=%s",
								helper.ClassifyStatusReadError(statusErr))
							return false, nil
						}
						statusReadsSucceeded++
						progress = helper.ClassifyVerifierProgress(expectedSubnets,
							firstObservation, helper.ParseVerifierStatusOutput(statusOutput.String()))
						return progress.AllStartedTerminal, nil
					})
				completionElapsed := time.Since(completionStart)
				// The census is recorded on every run, not only on a failing one, so a
				// subnet the service left alone or never reported is visible either way.
				log.Logger.Infof("%s", helper.FormatVerifierCensus(progress))
				log.Logger.Infof("verifier_status_read_failures count=%d", statusReadFailures)
				if err != nil {
					// Without a single successful read the test observed nothing, which is
					// not the same as the service leaving the verification incomplete.
					completionClassification := helper.ClassVerificationIncomplete
					if statusReadsSucceeded == 0 {
						completionClassification = helper.ClassVerifierStatusReadFailed
					}
					logDiagnosticLines(helper.FormatVerifierDiagnostics(progress, completionClassification))
				}
				helper.AssertWaitPollNoErr(err, fmt.Sprintf(
					"Network verification did not reach a terminal state for every restarted subnet within %s",
					constants.NetworkVerifierCompletionTimeout))

				By("Assert the expected egress failure for the subnet under test")
				resultClassification := helper.ClassifyVerifierFailure(progress, subnetUnderTest)
				if resultClassification != "" {
					logDiagnosticLines(helper.FormatVerifierDiagnostics(progress, resultClassification))
				}
				Expect(resultClassification).To(BeEmpty(),
					helper.ExplainClassification(resultClassification))

				By("The network verification result will be sync to cluster inflight check")
				var inflightLatest []helper.InflightSummary
				var freshInflight *helper.InflightSummary
				// Until a description is read, nothing has been observed; that is not a
				// verdict about the service.
				inflightClassification := helper.ClassSyncObservationFailed
				describeReadFailures := 0
				syncStart := time.Now()
				err = wait.PollUntilContextTimeout(
					context.Background(),
					constants.NetworkVerifierPoll,
					// This budget is the service expectation the case exists to police. Leave it.
					constants.NetworkVerifierSyncTimeout,
					false,
					func(context.Context) (bool, error) {
						detail, describeErr := clusterService.DescribeClusterAndReflect(clusterID)
						if describeErr != nil {
							// Retried inside the fixed budget, as the completion poll does.
							describeReadFailures++
							log.Logger.Infof("ocm_describe_read_failed error_class=%s",
								helper.ClassifyStatusReadError(describeErr))
							return false, nil
						}
						clusterDetail = detail
						// Require a check that is newer than the baseline and that names the
						// subnet under test. The generic "rosa verify network -c" footer appears
						// for any failed egress inflight and a repeated block may predate this
						// request, so neither is accepted on its own.
						summaries, inflightParseErr := helper.ParseFailedInflightChecks(
							clusterDetail.FailedInflightChecks)
						if inflightParseErr != nil {
							log.Logger.Infof("ocm_inflight_parse_error %v", inflightParseErr)
						}
						inflightLatest = summaries
						freshInflight, inflightClassification = helper.SelectFreshInflight(
							inflightBaseline, inflightLatest, subnetUnderTest)
						return freshInflight != nil, nil
					})
				syncElapsed := time.Since(syncStart)
				if err != nil {
					// Evidence for the service owners to trace sync enablement, run
					// association and update outcome. FormatInflightDiagnostics closes the
					// bundle with the verdict and the correlation caveat.
					log.Logger.Infof("cluster_shape control_plane=%q", clusterDetail.ControlPlane)
					log.Logger.Infof("ocm_describe_read_failures count=%d", describeReadFailures)
					logDiagnosticLines(helper.FormatVerifierObservations(progress))
					logDiagnosticLines(helper.FormatInflightDiagnostics(
						inflightBaseline, inflightLatest, inflightClassification))
					logDiagnosticLines(helper.FormatTimingDiagnostics(completionElapsed, syncElapsed))
				}
				helper.AssertWaitPollNoErr(err, fmt.Sprintf(
					"Fresh inflight details for the subnet under test did not appear within %s: %s",
					constants.NetworkVerifierSyncTimeout,
					helper.ExplainClassification(inflightClassification)))
				Expect(freshInflight).ToNot(BeNil())
				Expect(clusterDetail.FailedInflightChecks).
					To(ContainSubstring("Invalid configurations on subnet"))
			})

	})
