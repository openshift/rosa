// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package rosacli

import (
	"bytes"
	"errors"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/openshift/rosa/tests/utils/config"
)

const (
	testAdminClusterID = "cl-1"

	adminLeaseConflictOutput = "ERR: Failed to delete admin: status is 409, identifier is '409', " +
		"code is 'CLUSTERS-MGMT-409': Another IDP update in progress"
	adminGroupMissing404Output = "ERR: Failed to delete admin: status is 404, identifier is '404', " +
		"code is 'CLUSTERS-MGMT-404': User 'cluster-admin' does not exist on group 'cluster-admins'"
	adminIDPDeletedCLIOutput = "I: Successfully deleted identity provider 'cluster-admin' from cluster 'cl-1'"
	adminPresentCLIOutput    = "I: There is 'cluster-admin' user on cluster 'cl-1'. To login, run the following command:"
	adminAbsentCLIOutput     = "W: There is no 'cluster-admin' user on cluster 'cl-1'. To create it run the following command:"
)

// fakeRunnerResult is one result a fake command hands back.
type fakeRunnerResult struct {
	output string
	err    error
}

// fakeRunnerCommand stands in for the rosacli runner: it plays a fixed sequence of
// results, repeating the last one once the sequence is spent, and counts its runs.
type fakeRunnerCommand struct {
	results []fakeRunnerResult
	calls   int
}

func newFakeRunnerCommand(results ...fakeRunnerResult) *fakeRunnerCommand {
	return &fakeRunnerCommand{results: results}
}

func (f *fakeRunnerCommand) run() (bytes.Buffer, error) {
	f.calls++
	result := f.results[len(f.results)-1]
	if f.calls <= len(f.results) {
		result = f.results[f.calls-1]
	}
	return *bytes.NewBufferString(result.output), result.err
}

// clusterAdminIDPOnly is what `rosa list idp` shows once `rosa create admin` has run.
func clusterAdminIDPOnly() IDPList {
	return IDPList{IDPs: []IDP{{Name: config.ClusterAdminIDPName, Type: "HTPasswd"}}}
}

var _ = Describe("clusterAdminIDPSafeToDelete", func() {
	listing := func(list IDPList, err error) func() (IDPList, bytes.Buffer, error) {
		return func() (IDPList, bytes.Buffer, error) { return list, bytes.Buffer{}, err }
	}
	describing := func(output string, err error) func() (bytes.Buffer, error) {
		return func() (bytes.Buffer, error) { return *bytes.NewBufferString(output), err }
	}

	It("allows the deletion when the reserved provider holds the admin", func() {
		safe, reason := clusterAdminIDPSafeToDelete(adminDeletionCommands{
			listIDPs:      listing(clusterAdminIDPOnly(), nil),
			describeAdmin: describing(adminPresentCLIOutput, nil),
		})

		Expect(safe).To(BeTrue(), "the reserved provider holding the admin should be deletable, refused: %s", reason)
		Expect(reason).To(BeEmpty(), "an allowed deletion must not carry a refusal reason")
	})

	It("allows the deletion when other identity providers exist alongside it", func() {
		list := IDPList{IDPs: []IDP{
			{Name: "myhtpasswd", Type: "HTPasswd"},
			{Name: config.ClusterAdminIDPName, Type: "HTPasswd"},
			{Name: "mygithub", Type: "GitHub"},
		}}

		safe, reason := clusterAdminIDPSafeToDelete(adminDeletionCommands{
			listIDPs:      listing(list, nil),
			describeAdmin: describing(adminPresentCLIOutput, nil),
		})

		Expect(safe).To(BeTrue(), "unrelated providers must not block the deletion, refused: %s", reason)
	})

	It("refuses when no reserved provider exists", func() {
		list := IDPList{IDPs: []IDP{{Name: "myhtpasswd", Type: "HTPasswd"}}}

		safe, reason := clusterAdminIDPSafeToDelete(adminDeletionCommands{
			listIDPs:      listing(list, nil),
			describeAdmin: describing(adminPresentCLIOutput, nil),
		})

		Expect(safe).To(BeFalse(), "the deletion must be refused when the reserved provider is absent")
		Expect(reason).To(ContainSubstring("no 'cluster-admin' identity provider exists"),
			"the refusal reason should name the missing provider")
	})

	It("refuses when the reserved name is not an HTPasswd provider", func() {
		list := IDPList{IDPs: []IDP{{Name: config.ClusterAdminIDPName, Type: "GitHub"}}}

		safe, reason := clusterAdminIDPSafeToDelete(adminDeletionCommands{
			listIDPs:      listing(list, nil),
			describeAdmin: describing(adminPresentCLIOutput, nil),
		})

		Expect(safe).To(BeFalse(), "only an HTPasswd provider can hold the admin")
		Expect(reason).To(ContainSubstring("rather than HTPasswd"), "the refusal reason should name the wrong type")
	})

	It("refuses when the admin is no longer reported on the cluster", func() {
		safe, reason := clusterAdminIDPSafeToDelete(adminDeletionCommands{
			listIDPs:      listing(clusterAdminIDPOnly(), nil),
			describeAdmin: describing(adminAbsentCLIOutput, nil),
		})

		Expect(safe).To(BeFalse(), "there is nothing to finish once the admin is gone")
		Expect(reason).To(ContainSubstring("no longer reported"), "the refusal reason should say the admin is gone")
	})

	It("refuses when the identity providers cannot be listed", func() {
		safe, reason := clusterAdminIDPSafeToDelete(adminDeletionCommands{
			listIDPs:      listing(IDPList{}, errors.New("exit status 1")),
			describeAdmin: describing(adminPresentCLIOutput, nil),
		})

		Expect(safe).To(BeFalse(), "an unreadable provider list must not be treated as safe")
		Expect(reason).To(ContainSubstring("could not be read"), "the refusal reason should name the failed listing")
	})

	It("refuses when the admin cannot be described", func() {
		safe, reason := clusterAdminIDPSafeToDelete(adminDeletionCommands{
			listIDPs:      listing(clusterAdminIDPOnly(), nil),
			describeAdmin: describing("", errors.New("exit status 1")),
		})

		Expect(safe).To(BeFalse(), "an unreadable admin description must not be treated as safe")
		Expect(reason).To(ContainSubstring("could not be described"), "the refusal reason should name the failed describe")
	})
})

var _ = Describe("deleteAdminWithIDPRecovery", func() {
	var (
		previousInterval time.Duration
		previousTimeout  time.Duration
	)

	// The knobs are package-level in tests/utils/config, so they are shortened through
	// the exported helper the suite shares with the retry specs.
	shortenRetry := func(interval time.Duration, timeout time.Duration) {
		GinkgoHelper()
		previousInterval, previousTimeout = config.SetIDPConflictRetryForTest(interval, timeout)
		DeferCleanup(func() {
			config.SetIDPConflictRetryForTest(previousInterval, previousTimeout)
		})
	}

	halfFinishedDeleteAdmin := func() *fakeRunnerCommand {
		return newFakeRunnerCommand(
			fakeRunnerResult{adminLeaseConflictOutput, errors.New("exit status 1")},
			fakeRunnerResult{adminGroupMissing404Output, errors.New("exit status 1")},
		)
	}

	// describeAdmin is asked twice on the recovery path: once by the safety check, where
	// the admin must still be present, and once after the deletion, where it must be
	// gone. The default fake therefore reports present first and absent afterwards.
	adminGoneAfterDeletion := func() *fakeRunnerCommand {
		return newFakeRunnerCommand(
			fakeRunnerResult{adminPresentCLIOutput, nil},
			fakeRunnerResult{adminAbsentCLIOutput, nil},
		)
	}

	commandsWith := func(deleteAdmin, describeAdmin, deleteIDP *fakeRunnerCommand) adminDeletionCommands {
		return adminDeletionCommands{
			deleteAdmin: deleteAdmin.run,
			listIDPs: func() (IDPList, bytes.Buffer, error) {
				return clusterAdminIDPOnly(), bytes.Buffer{}, nil
			},
			describeAdmin: describeAdmin.run,
			deleteIDPOnce: deleteIDP.run,
		}
	}

	safeCommands := func(deleteAdmin, deleteIDP *fakeRunnerCommand) adminDeletionCommands {
		return commandsWith(deleteAdmin, adminGoneAfterDeletion(), deleteIDP)
	}

	It("finishes the deletion by deleting the reserved identity provider", func() {
		shortenRetry(time.Millisecond, 10*time.Second)
		deleteAdmin := halfFinishedDeleteAdmin()
		deleteIDP := newFakeRunnerCommand(fakeRunnerResult{adminIDPDeletedCLIOutput, nil})

		output, err := deleteAdminWithIDPRecovery(testAdminClusterID, safeCommands(deleteAdmin, deleteIDP))

		Expect(err).ToNot(HaveOccurred(), "the recovery should have finished the deletion")
		Expect(deleteIDP.calls).To(Equal(1), "the identity provider deletion must run exactly once")
		Expect(config.AdminDeletionReported(output.String())).To(BeTrue(),
			"the combined output must report the admin as deleted, got: %s", output.String())
	})

	It("skips the recovery and returns the original error when the safety check refuses", func() {
		shortenRetry(time.Millisecond, time.Second)
		originalErr := errors.New("exit status 1")
		deleteAdmin := newFakeRunnerCommand(
			fakeRunnerResult{adminLeaseConflictOutput, errors.New("exit status 1")},
			fakeRunnerResult{adminGroupMissing404Output, originalErr},
		)
		deleteIDP := newFakeRunnerCommand(fakeRunnerResult{adminIDPDeletedCLIOutput, nil})

		commands := safeCommands(deleteAdmin, deleteIDP)
		// No reserved provider on the cluster, so the admin is held elsewhere.
		commands.listIDPs = func() (IDPList, bytes.Buffer, error) {
			return IDPList{IDPs: []IDP{{Name: "myhtpasswd", Type: "HTPasswd"}}}, bytes.Buffer{}, nil
		}

		output, err := deleteAdminWithIDPRecovery(testAdminClusterID, commands)

		Expect(err).To(MatchError(originalErr), "the original error must be returned when recovery is refused")
		Expect(deleteIDP.calls).To(Equal(0), "nothing may be deleted when the safety check refuses")
		Expect(output.String()).To(Equal(adminGroupMissing404Output),
			"the original output must be returned unchanged")
	})

	It("retries the identity provider deletion until the shared deadline runs out", func() {
		const budget = 200 * time.Millisecond
		shortenRetry(5*time.Millisecond, budget)

		// Distinct messages, so the returned error cannot be confused with the delete
		// admin one even though both are "exit status 1" in real life.
		deleteAdminErr := errors.New("exit status 1: delete admin reported the missing membership")
		recoveryConflictErr := errors.New("exit status 1: delete idp hit the lease conflict")

		deleteAdmin := newFakeRunnerCommand(
			fakeRunnerResult{adminLeaseConflictOutput, errors.New("exit status 1: delete admin hit the conflict")},
			fakeRunnerResult{adminGroupMissing404Output, deleteAdminErr},
		)
		// The admin stays present on every describe, so the safety check keeps saying
		// yes and only the budget can end the run.
		describeAdmin := newFakeRunnerCommand(fakeRunnerResult{adminPresentCLIOutput, nil})
		deleteIDP := newFakeRunnerCommand(fakeRunnerResult{adminLeaseConflictOutput, recoveryConflictErr})

		started := time.Now()
		output, err := deleteAdminWithIDPRecovery(
			testAdminClusterID, commandsWith(deleteAdmin, describeAdmin, deleteIDP))
		elapsed := time.Since(started)

		Expect(deleteIDP.calls).To(BeNumerically(">=", 2),
			"the recovery must be retried rather than abandoned after one conflict, ran %d time(s)",
			deleteIDP.calls)
		Expect(elapsed).To(BeNumerically(">=", budget),
			"the run must have ended because the budget was spent, not early, took %s of %s", elapsed, budget)
		Expect(err).To(MatchError(recoveryConflictErr),
			"the last recovery error must be returned, not the delete admin error or a context error")
		Expect(err.Error()).ToNot(ContainSubstring("delete admin reported"),
			"the delete admin error must not be the one reported")
		Expect(config.AdminDeletionReported(output.String())).To(BeFalse(),
			"nothing was deleted, so the output must not claim the admin is gone")
	})

	It("succeeds when the admin is gone after the recovery", func() {
		shortenRetry(time.Millisecond, 10*time.Second)
		deleteAdmin := halfFinishedDeleteAdmin()
		describeAdmin := adminGoneAfterDeletion()
		deleteIDP := newFakeRunnerCommand(fakeRunnerResult{adminIDPDeletedCLIOutput, nil})

		output, err := deleteAdminWithIDPRecovery(
			testAdminClusterID, commandsWith(deleteAdmin, describeAdmin, deleteIDP))

		Expect(err).ToNot(HaveOccurred(), "the admin was gone afterwards, so the recovery succeeded")
		Expect(describeAdmin.calls).To(Equal(2),
			"the admin must be described again after the deletion to confirm it is gone")
		Expect(config.AdminDeletionReported(output.String())).To(BeTrue(),
			"the combined output must report the admin as deleted, got: %s", output.String())
	})

	It("fails when the admin is still reported after the recovery", func() {
		shortenRetry(time.Millisecond, 10*time.Second)
		deleteAdmin := halfFinishedDeleteAdmin()
		// Still reported afterwards: another HTPasswd provider holds the admin, which
		// `rosa describe admin` cannot distinguish before the deletion.
		describeAdmin := newFakeRunnerCommand(fakeRunnerResult{adminPresentCLIOutput, nil})
		deleteIDP := newFakeRunnerCommand(fakeRunnerResult{adminIDPDeletedCLIOutput, nil})

		_, err := deleteAdminWithIDPRecovery(
			testAdminClusterID, commandsWith(deleteAdmin, describeAdmin, deleteIDP))

		Expect(err).To(HaveOccurred(), "an admin still held elsewhere must not be reported as deleted")
		Expect(err.Error()).To(ContainSubstring("another HTPasswd identity provider holds it"),
			"the error should say why the cleanup is incomplete")
		Expect(deleteIDP.calls).To(Equal(1), "the incomplete cleanup must not be retried")
	})

	It("fails when the admin cannot be described after the recovery", func() {
		shortenRetry(time.Millisecond, 10*time.Second)
		describeErr := errors.New("exit status 1")
		deleteAdmin := halfFinishedDeleteAdmin()
		describeAdmin := newFakeRunnerCommand(
			fakeRunnerResult{adminPresentCLIOutput, nil},
			fakeRunnerResult{"", describeErr},
		)
		deleteIDP := newFakeRunnerCommand(fakeRunnerResult{adminIDPDeletedCLIOutput, nil})

		_, err := deleteAdminWithIDPRecovery(
			testAdminClusterID, commandsWith(deleteAdmin, describeAdmin, deleteIDP))

		Expect(err).To(MatchError(describeErr), "the describe failure must be reported")
		Expect(err.Error()).To(ContainSubstring("could not be described"),
			"the error should say the deletion could not be confirmed")
	})

	It("returns a group-membership 404 from the identity provider deletion without looping", func() {
		shortenRetry(time.Millisecond, 10*time.Second)
		recoveryErr := errors.New("exit status 1")
		deleteAdmin := halfFinishedDeleteAdmin()
		deleteIDP := newFakeRunnerCommand(fakeRunnerResult{adminGroupMissing404Output, recoveryErr})

		output, err := deleteAdminWithIDPRecovery(testAdminClusterID, safeCommands(deleteAdmin, deleteIDP))

		Expect(err).To(MatchError(recoveryErr), "the recovery error must be returned")
		Expect(deleteIDP.calls).To(Equal(1), "an unrecoverable recovery failure must not be retried")
		Expect(config.AdminDeletionReported(output.String())).To(BeFalse(),
			"nothing was deleted, so the output must not claim the admin is gone")
	})
})

var _ = Describe("recordAdminDeletion", func() {
	It("stops tracking the cluster once the deletion succeeded", func() {
		service := &userService{adminCreated: []string{testAdminClusterID, "cl-2"}}

		service.recordAdminDeletion(testAdminClusterID, nil)

		Expect(service.adminCreated).ToNot(ContainElement(testAdminClusterID),
			"a deleted admin must no longer be tracked")
		Expect(service.adminCreated).To(ContainElement("cl-2"), "other clusters must stay tracked")
	})

	It("keeps tracking the cluster when the cleanup is incomplete", func() {
		service := &userService{adminCreated: []string{testAdminClusterID}}

		service.recordAdminDeletion(testAdminClusterID, errors.New("cleanup is incomplete"))

		Expect(service.adminCreated).To(ContainElement(testAdminClusterID),
			"an incomplete cleanup must leave the cluster tracked so it is retried")
	})
})
