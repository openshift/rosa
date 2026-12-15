// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"bytes"
	"errors"
	"fmt"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func idpRetryBuffer(content string) bytes.Buffer {
	return *bytes.NewBufferString(content)
}

// shortenIDPConflictRetry makes the retry knobs test-sized for the duration of the
// current spec so the suite does not wait the production 30s/10m.
func shortenIDPConflictRetry(interval time.Duration, timeout time.Duration) {
	GinkgoHelper()
	previousInterval := idpConflictRetryInterval
	previousTimeout := idpConflictRetryTimeout
	idpConflictRetryInterval = interval
	idpConflictRetryTimeout = timeout
	DeferCleanup(func() {
		idpConflictRetryInterval = previousInterval
		idpConflictRetryTimeout = previousTimeout
	})
}

const (
	leaseConflictOutput = "ERR: Failed to add IDP to cluster 'cl-1': status is 409, identifier is '409', " +
		"code is 'CLUSTERS-MGMT-409': Another IDP update in progress"
	duplicateNameConflictOutput = "ERR: Failed to add IDP to cluster 'cl-1': status is 409, identifier is '409', " +
		"code is 'CLUSTERS-MGMT-409': Identity Provider Name 'myhtpasswd' already exists"
)

var _ = Describe("isIDPLeaseConflict", func() {
	DescribeTable("classifies IDP lease conflicts",
		func(outContent string, err error, expected bool) {
			Expect(isIDPLeaseConflict(idpRetryBuffer(outContent), err)).To(Equal(expected),
				"wrong classification for output %q and error %v", outContent, err)
		},
		Entry("empty output and no error", "", nil, false),
		Entry("lease conflict in output", leaseConflictOutput, nil, true),
		Entry("lease conflict in error", "", errors.New(leaseConflictOutput), true),
		Entry("lease reason only, without the error code", "Another IDP update in progress", nil, true),
		Entry("lease reason in a different case", "another idp UPDATE in progress", nil, true),
		Entry("lease reason wrapped over two lines", "ERR: code is 'CLUSTERS-MGMT-409': Another IDP\nupdate in progress",
			nil, true),
		Entry("reworded lease reason alongside the error code",
			"status is 409, code is 'CLUSTERS-MGMT-409': Another IDP update is already in progress", nil, true),
		Entry("bare CLUSTERS-MGMT-409 without the lease marker",
			"status is 409, code is 'CLUSTERS-MGMT-409': conflict", nil, false),
		Entry("duplicate IDP name conflict is permanent", duplicateNameConflictOutput, nil, false),
		Entry("duplicate IDP name conflict wrapped over two lines",
			"code is 'CLUSTERS-MGMT-409': Identity Provider Name\n'myhtpasswd' already exists", nil, false),
		Entry("reserved name is rejected by the CLI before any request",
			"ERR: the name \"cluster-admin\" is reserved for admin user IDP", nil, false),
		Entry("server error", "code is 'CLUSTERS-MGMT-500': internal error",
			errors.New("exit status 1"), false),
		Entry("CLI validation failure",
			"ERR: Expected a valid IDP type. Options are [github gitlab google htpasswd ldap openid]",
			errors.New("exit status 1"), false),
		Entry("unrelated 409 on another resource",
			"the object has been modified", errors.New("409"), false),
	)
})

var _ = Describe("RetryOnIDPConflict", func() {
	It("keeps the agreed retry interval and total retry budget", func() {
		Expect(idpConflictRetryInterval).To(Equal(30*time.Second), "the agreed retry interval changed")
		Expect(idpConflictRetryTimeout).To(Equal(10*time.Minute), "the agreed total retry budget changed")
	})

	It("runs the first attempt immediately, without waiting for the interval", func() {
		// An interval longer than the spec could ever wait for proves the first
		// attempt does not sit behind it.
		shortenIDPConflictRetry(time.Hour, time.Hour)
		calls := 0

		out, err := RetryOnIDPConflict("rosa create idp", func() (bytes.Buffer, error) {
			calls++
			return idpRetryBuffer("Identity Provider 'myhtpasswd' has been created"), nil
		})

		Expect(err).ToNot(HaveOccurred(), "a succeeding command must not report an error")
		Expect(out.String()).To(ContainSubstring("has been created"), "the command output was not returned")
		Expect(calls).To(Equal(1), "the first attempt did not run immediately")
	})

	It("returns immediately when fn succeeds", func() {
		shortenIDPConflictRetry(time.Millisecond, time.Second)
		calls := 0

		out, err := RetryOnIDPConflict("rosa create idp", func() (bytes.Buffer, error) {
			calls++
			return idpRetryBuffer("Identity Provider 'myhtpasswd' has been created"), nil
		})

		Expect(err).ToNot(HaveOccurred(), "a succeeding command must not report an error")
		Expect(out.String()).To(ContainSubstring("has been created"), "the command output was not returned")
		Expect(calls).To(Equal(1), "a succeeding command must run exactly once")
	})

	It("treats a success as a success even when the output mentions a past conflict", func() {
		shortenIDPConflictRetry(time.Millisecond, time.Second)
		calls := 0

		out, err := RetryOnIDPConflict("rosa create idp", func() (bytes.Buffer, error) {
			calls++
			return idpRetryBuffer(leaseConflictOutput), nil
		})

		Expect(err).ToNot(HaveOccurred(), "a nil error must win over conflict text in the output")
		Expect(out.String()).To(Equal(leaseConflictOutput), "the command output was not returned unchanged")
		Expect(calls).To(Equal(1), "a succeeding command must not be retried")
	})

	It("returns immediately when fn fails with a non-conflict error", func() {
		shortenIDPConflictRetry(time.Millisecond, time.Second)
		calls := 0
		expectedErr := errors.New("exit status 1")

		out, err := RetryOnIDPConflict("rosa create idp", func() (bytes.Buffer, error) {
			calls++
			return idpRetryBuffer("ERR: Expected a valid IDP type"), expectedErr
		})

		Expect(err).To(MatchError(expectedErr), "a validation failure must be returned unchanged")
		Expect(out.String()).To(Equal("ERR: Expected a valid IDP type"), "the command output was not returned unchanged")
		Expect(calls).To(Equal(1), "a validation failure must not be retried")
	})

	It("does not retry a permanent duplicate name conflict", func() {
		shortenIDPConflictRetry(time.Millisecond, time.Second)
		calls := 0
		expectedErr := errors.New("exit status 1")

		out, err := RetryOnIDPConflict("rosa create idp", func() (bytes.Buffer, error) {
			calls++
			return idpRetryBuffer(duplicateNameConflictOutput), expectedErr
		})

		Expect(err).To(MatchError(expectedErr), "a permanent conflict must be returned unchanged")
		Expect(out.String()).To(Equal(duplicateNameConflictOutput), "the command output was not returned unchanged")
		Expect(calls).To(Equal(1), "a permanent conflict must not be retried")
	})

	It("retries the lease conflict until fn succeeds", func() {
		shortenIDPConflictRetry(time.Millisecond, 10*time.Second)
		calls := 0

		out, err := RetryOnIDPConflict("rosa create admin", func() (bytes.Buffer, error) {
			calls++
			if calls < 3 {
				return idpRetryBuffer(leaseConflictOutput), errors.New("exit status 1")
			}
			return idpRetryBuffer("Admin account has been added"), nil
		})

		Expect(err).ToNot(HaveOccurred(), "the retry should have reached the succeeding attempt")
		Expect(out.String()).To(Equal("Admin account has been added"), "the last attempt's output was not returned")
		Expect(calls).To(Equal(3), "the lease conflict was not retried until success")
	})

	It("stops retrying when the lease conflict turns into another error", func() {
		shortenIDPConflictRetry(time.Millisecond, 10*time.Second)
		calls := 0
		finalErr := errors.New("exit status 1")

		out, err := RetryOnIDPConflict("rosa delete idp", func() (bytes.Buffer, error) {
			calls++
			if calls < 2 {
				return idpRetryBuffer(leaseConflictOutput), errors.New("exit status 1")
			}
			return idpRetryBuffer("ERR: code is 'CLUSTERS-MGMT-500': internal error"), finalErr
		})

		Expect(err).To(MatchError(finalErr), "the non-conflict error must end the retry")
		Expect(out.String()).To(ContainSubstring("CLUSTERS-MGMT-500"), "the last attempt's output was not returned")
		Expect(calls).To(Equal(2), "the retry should have stopped on the second attempt")
	})

	It("returns the last conflict output and error when the budget runs out", func() {
		shortenIDPConflictRetry(20*time.Millisecond, 400*time.Millisecond)
		calls := 0
		conflictErr := errors.New("exit status 1: " + leaseConflictOutput)

		out, err := RetryOnIDPConflict("rosa delete admin", func() (bytes.Buffer, error) {
			calls++
			return idpRetryBuffer(fmt.Sprintf("%s (attempt-%d)", leaseConflictOutput, calls)), conflictErr
		})

		Expect(err).To(MatchError(conflictErr), "the last conflict error must be returned, not a context error")
		Expect(err.Error()).To(ContainSubstring("Another IDP update in progress"),
			"the returned error lost the conflict reason")
		Expect(out.String()).To(ContainSubstring(fmt.Sprintf("attempt-%d", calls)),
			"the last attempt's output was not returned")
		// How many attempts fit in the budget is up to the scheduler, so it is not
		// asserted here; the retry-until-success spec covers the repetition.
	})
})

const (
	adminDeletedOutput      = "I: Admin user 'cluster-admin' has been deleted from cluster 'cl-1'"
	adminGroupMissingOutput = "ERR: Failed to delete admin: status is 404, identifier is '404', " +
		"code is 'CLUSTERS-MGMT-404': User 'cluster-admin' does not exist on group 'cluster-admins'"
	adminIDPDeletedOutput = "I: Successfully deleted identity provider 'cluster-admin' from cluster 'cl-1'"
)

type fakeResult struct {
	output string
	err    error
}

// fakeCommand stands in for the rosacli runner: it plays a fixed sequence of results,
// repeating the last one once the sequence is spent, and counts how often it ran.
type fakeCommand struct {
	results []fakeResult
	calls   int
}

func newFakeCommand(results ...fakeResult) *fakeCommand {
	return &fakeCommand{results: results}
}

func (f *fakeCommand) run() (bytes.Buffer, error) {
	f.calls++
	result := f.results[len(f.results)-1]
	if f.calls <= len(f.results) {
		result = f.results[f.calls-1]
	}
	return idpRetryBuffer(result.output), result.err
}

// recoveryAllowed and recoveryRefused stand in for the caller's safety check.
func recoveryAllowed() (bool, string) { return true, "" }

func recoveryRefused(reason string) func() (bool, string) {
	return func() (bool, string) { return false, reason }
}

var _ = Describe("AdminDeletionReported", func() {
	DescribeTable("accepts either way the cluster-admin user can be reported as gone",
		func(text string, expected bool) {
			Expect(AdminDeletionReported(text)).To(Equal(expected),
				"wrong classification for output %q", text)
		},
		Entry("empty output", "", false),
		Entry("delete admin removed it", adminDeletedOutput, true),
		Entry("the identity provider holding it was deleted", adminIDPDeletedOutput, true),
		Entry("both messages, as the recovery returns them", adminDeletedOutput+"\n"+adminIDPDeletedOutput, true),
		Entry("message wrapped over two lines", "I: Admin user 'cluster-admin' has been\ndeleted from cluster 'cl-1'", true),
		Entry("a different identity provider was deleted",
			"I: Successfully deleted identity provider 'myhtpasswd' from cluster 'cl-1'", false),
		Entry("the group membership was already gone", adminGroupMissingOutput, false),
		Entry("the admin was only described", "I: There is 'cluster-admin' user on cluster 'cl-1'", false),
		Entry("an unrelated success", "I: Identity Provider 'myhtpasswd' has been created", false),
	)
})

var _ = Describe("RetryOnIDPConflictWithAdminRecovery", func() {
	const cluster = "cl-1"

	It("deletes the identity provider when a conflict left the deletion half finished", func() {
		shortenIDPConflictRetry(time.Millisecond, 10*time.Second)
		deleteAdmin := newFakeCommand(
			fakeResult{leaseConflictOutput, errors.New("exit status 1")},
			fakeResult{adminGroupMissingOutput, errors.New("exit status 1")},
		)
		deleteIDP := newFakeCommand(fakeResult{adminIDPDeletedOutput, nil})

		out, err := RetryOnIDPConflictWithAdminRecovery(
			"rosa delete admin", cluster, deleteAdmin.run, recoveryAllowed, deleteIDP.run)

		Expect(err).ToNot(HaveOccurred(), "the recovery should have finished the deletion")
		Expect(deleteIDP.calls).To(Equal(1), "the identity provider deletion must run exactly once")
		Expect(out.String()).To(ContainSubstring(adminGroupMissingOutput),
			"the delete admin output was dropped from the combined output")
		Expect(out.String()).To(ContainSubstring(adminIDPDeletedOutput),
			"the identity provider deletion output was dropped from the combined output")
		Expect(AdminDeletionReported(out.String())).To(BeTrue(),
			"the combined output must report the admin as deleted")
	})

	It("skips the recovery and returns the original error when it is not safe", func() {
		shortenIDPConflictRetry(time.Millisecond, time.Second)
		originalErr := errors.New("exit status 1")
		deleteAdmin := newFakeCommand(
			fakeResult{leaseConflictOutput, errors.New("exit status 1")},
			fakeResult{adminGroupMissingOutput, originalErr},
		)
		deleteIDP := newFakeCommand(fakeResult{adminIDPDeletedOutput, nil})

		out, err := RetryOnIDPConflictWithAdminRecovery(
			"rosa delete admin", cluster, deleteAdmin.run,
			recoveryRefused("no 'cluster-admin' identity provider exists"), deleteIDP.run)

		Expect(err).To(MatchError(originalErr), "the original error must be returned when recovery is refused")
		Expect(deleteIDP.calls).To(Equal(0), "nothing may be deleted when the safety check refuses")
		Expect(out.String()).To(Equal(adminGroupMissingOutput), "the original output must be returned unchanged")
	})

	It("does not start the deletion when the budget ran out while the safety check ran", func() {
		// The safety check outlives the whole budget, so by the time it answers the
		// poll context is already done and nothing destructive may begin.
		shortenIDPConflictRetry(time.Millisecond, 50*time.Millisecond)
		originalErr := errors.New("exit status 1")
		deleteAdmin := newFakeCommand(
			fakeResult{leaseConflictOutput, errors.New("exit status 1")},
			fakeResult{adminGroupMissingOutput, originalErr},
		)
		deleteIDP := newFakeCommand(fakeResult{adminIDPDeletedOutput, nil})
		slowCheck := func() (bool, string) {
			time.Sleep(250 * time.Millisecond)
			return true, ""
		}

		out, err := RetryOnIDPConflictWithAdminRecovery(
			"rosa delete admin", cluster, deleteAdmin.run, slowCheck, deleteIDP.run)

		Expect(err).To(MatchError(originalErr), "the original error must be returned once the budget is spent")
		Expect(deleteIDP.calls).To(Equal(0), "no deletion may start after the deadline has passed")
		Expect(out.String()).To(Equal(adminGroupMissingOutput), "the original output must be returned unchanged")
	})

	It("returns a missing group membership untouched when no conflict preceded it", func() {
		shortenIDPConflictRetry(time.Millisecond, time.Second)
		expectedErr := errors.New("exit status 1")
		deleteAdmin := newFakeCommand(fakeResult{adminGroupMissingOutput, expectedErr})
		deleteIDP := newFakeCommand(fakeResult{adminIDPDeletedOutput, nil})

		out, err := RetryOnIDPConflictWithAdminRecovery(
			"rosa delete admin", cluster, deleteAdmin.run, recoveryAllowed, deleteIDP.run)

		Expect(err).To(MatchError(expectedErr), "a genuinely absent admin must be reported immediately")
		Expect(deleteAdmin.calls).To(Equal(1), "a genuinely absent admin must not be retried")
		Expect(deleteIDP.calls).To(Equal(0), "no recovery may run without a preceding lease conflict")
		Expect(out.String()).To(Equal(adminGroupMissingOutput), "the original output must be returned unchanged")
	})

	It("retries the identity provider deletion when that hits a conflict of its own", func() {
		shortenIDPConflictRetry(time.Millisecond, 10*time.Second)
		deleteAdmin := newFakeCommand(
			fakeResult{leaseConflictOutput, errors.New("exit status 1")},
			fakeResult{adminGroupMissingOutput, errors.New("exit status 1")},
		)
		deleteIDP := newFakeCommand(
			fakeResult{leaseConflictOutput, errors.New("exit status 1")},
			fakeResult{adminIDPDeletedOutput, nil},
		)

		out, err := RetryOnIDPConflictWithAdminRecovery(
			"rosa delete admin", cluster, deleteAdmin.run, recoveryAllowed, deleteIDP.run)

		Expect(err).ToNot(HaveOccurred(), "a conflict on the recovery should be retried to success")
		Expect(deleteIDP.calls).To(Equal(2), "the recovery should have been attempted twice")
		Expect(AdminDeletionReported(out.String())).To(BeTrue(),
			"the combined output must report the admin as deleted")
	})

	It("does not loop when the identity provider deletion also reports the missing membership", func() {
		shortenIDPConflictRetry(time.Millisecond, 10*time.Second)
		recoveryErr := errors.New("exit status 1")
		deleteAdmin := newFakeCommand(
			fakeResult{leaseConflictOutput, errors.New("exit status 1")},
			fakeResult{adminGroupMissingOutput, errors.New("exit status 1")},
		)
		deleteIDP := newFakeCommand(fakeResult{adminGroupMissingOutput, recoveryErr})

		out, err := RetryOnIDPConflictWithAdminRecovery(
			"rosa delete admin", cluster, deleteAdmin.run, recoveryAllowed, deleteIDP.run)

		Expect(err).To(MatchError(recoveryErr), "the recovery error must be returned")
		Expect(deleteIDP.calls).To(Equal(1), "an unrecoverable recovery failure must not be retried")
		Expect(AdminDeletionReported(out.String())).To(BeFalse(),
			"nothing was deleted, so the output must not claim the admin is gone")
	})

	It("returns the last error when the budget runs out during the recovery", func() {
		shortenIDPConflictRetry(20*time.Millisecond, 400*time.Millisecond)
		recoveryErr := errors.New("exit status 1: " + leaseConflictOutput)
		deleteAdmin := newFakeCommand(
			fakeResult{leaseConflictOutput, errors.New("exit status 1")},
			fakeResult{adminGroupMissingOutput, errors.New("exit status 1")},
		)
		deleteIDP := newFakeCommand(fakeResult{leaseConflictOutput, recoveryErr})

		out, err := RetryOnIDPConflictWithAdminRecovery(
			"rosa delete admin", cluster, deleteAdmin.run, recoveryAllowed, deleteIDP.run)

		Expect(err).To(MatchError(recoveryErr), "the last recovery error must be returned, not a context error")
		Expect(AdminDeletionReported(out.String())).To(BeFalse(),
			"nothing was deleted, so the output must not claim the admin is gone")
	})

	It("returns an unrelated failure unchanged and never deletes the identity provider", func() {
		shortenIDPConflictRetry(time.Millisecond, time.Second)
		expectedErr := errors.New("exit status 1")
		deleteAdmin := newFakeCommand(
			fakeResult{"ERR: code is 'CLUSTERS-MGMT-500': internal error", expectedErr},
		)
		deleteIDP := newFakeCommand(fakeResult{adminIDPDeletedOutput, nil})

		out, err := RetryOnIDPConflictWithAdminRecovery(
			"rosa delete admin", cluster, deleteAdmin.run, recoveryAllowed, deleteIDP.run)

		Expect(err).To(MatchError(expectedErr), "an unrelated failure must be returned unchanged")
		Expect(deleteAdmin.calls).To(Equal(1), "an unrelated failure must not be retried")
		Expect(deleteIDP.calls).To(Equal(0), "no recovery may run for an unrelated failure")
		Expect(out.String()).To(ContainSubstring("CLUSTERS-MGMT-500"), "the command output was not returned")
	})

	It("still deletes the admin without recovery when the command succeeds", func() {
		shortenIDPConflictRetry(time.Millisecond, time.Second)
		deleteAdmin := newFakeCommand(fakeResult{adminDeletedOutput, nil})
		deleteIDP := newFakeCommand(fakeResult{adminIDPDeletedOutput, nil})

		out, err := RetryOnIDPConflictWithAdminRecovery(
			"rosa delete admin", cluster, deleteAdmin.run, recoveryAllowed, deleteIDP.run)

		Expect(err).ToNot(HaveOccurred(), "a succeeding delete admin must not report an error")
		Expect(deleteAdmin.calls).To(Equal(1), "a succeeding delete admin must run exactly once")
		Expect(deleteIDP.calls).To(Equal(0), "no recovery may run when the command succeeds")
		Expect(out.String()).To(Equal(adminDeletedOutput), "the command output was not returned unchanged")
	})
})
