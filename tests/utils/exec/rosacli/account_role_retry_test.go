// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package rosacli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// Synthetic fixtures shaped like the errors the runner returns for
// `rosa list account-roles`. The runner folds the command output into the error,
// so these carry the same text an assertion would print. Names and identifiers
// are placeholders, not values from any account or job.
const (
	listRoleTagsNoSuchEntityErr = "exit status 1: ERR: Failed to get account roles: " +
		"operation error IAM: ListRoleTags, https response error StatusCode: 404, " +
		"RequestID: 00000000-0000-0000-0000-000000000000, " +
		"NoSuchEntity: The role with name test-prefix-HCP-ROSA-Worker-Role cannot be found.\n"

	createRoleNoSuchEntityErr = "exit status 1: ERR: There was an error creating the ocm user role: " +
		"operation error IAM: CreateRole, https response error StatusCode: 404, " +
		"RequestID: 00000000-0000-0000-0000-000000000000, " +
		"api error NoSuchEntity: Scope ARN: arn:aws:iam::aws:policy/notexisted does not exist.\n"

	listRoleTagsAccessDeniedErr = "exit status 1: ERR: Failed to get account roles: " +
		"operation error IAM: ListRoleTags, https response error StatusCode: 403, " +
		"RequestID: 00000000-0000-0000-0000-000000000000, " +
		"AccessDenied: User is not authorized to perform iam:ListRoleTags.\n"
)

func accountRoleRetryBuffer(content string) bytes.Buffer {
	return *bytes.NewBufferString(content)
}

func accountRoleRetryList(roleName string) AccountRoleList {
	return AccountRoleList{
		AccountRoleList: []*AccountRole{
			{
				RoleName: roleName,
				RoleType: "Installer",
			},
		},
	}
}

var _ = Describe("isListRoleTagsNoSuchEntity", func() {
	DescribeTable("classifies account-role listing failures",
		func(outContent string, err error, expected bool) {
			Expect(isListRoleTagsNoSuchEntity(accountRoleRetryBuffer(outContent), err)).To(Equal(expected))
		},
		Entry("ListRoleTags NoSuchEntity in the error",
			"", errors.New(listRoleTagsNoSuchEntityErr), true),
		Entry("ListRoleTags NoSuchEntity in the output",
			listRoleTagsNoSuchEntityErr, errors.New("exit status 1"), true),
		Entry("NoSuchEntity from another IAM operation",
			"", errors.New(createRoleNoSuchEntityErr), false),
		Entry("ListRoleTags failure that is not NoSuchEntity",
			"", errors.New(listRoleTagsAccessDeniedErr), false),
		Entry("cannot be found without the operation name",
			"", errors.New("exit status 1: ERR: The role with name test-prefix-Installer-Role cannot be found."), false),
		Entry("matching output but no error",
			listRoleTagsNoSuchEntityErr, nil, false),
		Entry("empty output and no error", "", nil, false),
	)
})

var _ = Describe("RetryListAccountRoleOnRoleTagsNotFound", func() {
	const retryDelay = time.Millisecond

	// neverElapses keeps the retry wait pending so a cancellation spec resolves
	// through the context instead of through the timer.
	const neverElapses = time.Hour

	It("returns on the first attempt when the listing succeeds", func(ctx SpecContext) {
		calls := 0
		expected := accountRoleRetryList("test-prefix-HCP-ROSA-Installer-Role")

		accountRoleList, out, err := RetryListAccountRoleOnRoleTagsNotFound(ctx,
			func() (AccountRoleList, bytes.Buffer, error) {
				calls++
				return expected, accountRoleRetryBuffer("listed"), nil
			}, ListAccountRoleMaxAttempts, retryDelay)

		Expect(err).ToNot(HaveOccurred())
		Expect(accountRoleList).To(Equal(expected))
		Expect(out.String()).To(Equal("listed"))
		Expect(calls).To(Equal(1))
	})

	It("retries the listing and returns the later success", func(ctx SpecContext) {
		calls := 0
		expected := accountRoleRetryList("test-prefix-HCP-ROSA-Installer-Role")

		accountRoleList, out, err := RetryListAccountRoleOnRoleTagsNotFound(ctx,
			func() (AccountRoleList, bytes.Buffer, error) {
				calls++
				if calls < 2 {
					return AccountRoleList{},
						accountRoleRetryBuffer(listRoleTagsNoSuchEntityErr),
						errors.New(listRoleTagsNoSuchEntityErr)
				}
				return expected, accountRoleRetryBuffer("listed"), nil
			}, ListAccountRoleMaxAttempts, retryDelay)

		Expect(err).ToNot(HaveOccurred())
		Expect(accountRoleList).To(Equal(expected))
		Expect(out.String()).To(Equal("listed"))
		Expect(calls).To(Equal(2))
	})

	It("stops after the attempt cap and returns the last error", func(ctx SpecContext) {
		calls := 0

		accountRoleList, out, err := RetryListAccountRoleOnRoleTagsNotFound(ctx,
			func() (AccountRoleList, bytes.Buffer, error) {
				calls++
				return AccountRoleList{},
					accountRoleRetryBuffer(fmt.Sprintf("attempt-%d", calls)),
					fmt.Errorf("attempt-%d: %s", calls, listRoleTagsNoSuchEntityErr)
			}, ListAccountRoleMaxAttempts, retryDelay)

		Expect(calls).To(Equal(ListAccountRoleMaxAttempts))
		Expect(calls).To(Equal(3))
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(HavePrefix(fmt.Sprintf("attempt-%d", ListAccountRoleMaxAttempts)))
		Expect(out.String()).To(Equal(fmt.Sprintf("attempt-%d", ListAccountRoleMaxAttempts)))
		Expect(accountRoleList.AccountRoleList).To(BeEmpty())
	})

	It("returns immediately on an error it does not match", func(ctx SpecContext) {
		calls := 0
		expectedErr := errors.New(createRoleNoSuchEntityErr)

		_, out, err := RetryListAccountRoleOnRoleTagsNotFound(ctx,
			func() (AccountRoleList, bytes.Buffer, error) {
				calls++
				return AccountRoleList{}, accountRoleRetryBuffer(createRoleNoSuchEntityErr), expectedErr
			}, ListAccountRoleMaxAttempts, retryDelay)

		Expect(err).To(MatchError(expectedErr))
		Expect(out.String()).To(Equal(createRoleNoSuchEntityErr))
		Expect(calls).To(Equal(1))
	})

	It("makes a single attempt when the cap is below one", func(ctx SpecContext) {
		calls := 0
		expectedErr := errors.New(listRoleTagsNoSuchEntityErr)

		_, _, err := RetryListAccountRoleOnRoleTagsNotFound(ctx,
			func() (AccountRoleList, bytes.Buffer, error) {
				calls++
				return AccountRoleList{}, accountRoleRetryBuffer(listRoleTagsNoSuchEntityErr), expectedErr
			}, 0, retryDelay)

		Expect(err).To(MatchError(expectedErr))
		Expect(calls).To(Equal(1))
	})

	It("does not list when the context is already cancelled", func(ctx SpecContext) {
		calls := 0
		cancelledCtx, cancel := context.WithCancel(ctx)
		cancel()

		accountRoleList, out, err := RetryListAccountRoleOnRoleTagsNotFound(cancelledCtx,
			func() (AccountRoleList, bytes.Buffer, error) {
				calls++
				return accountRoleRetryList("test-prefix-HCP-ROSA-Installer-Role"),
					accountRoleRetryBuffer("listed"), nil
			}, ListAccountRoleMaxAttempts, neverElapses)

		Expect(calls).To(BeZero())
		Expect(err).To(MatchError(context.Canceled))
		Expect(out.String()).To(BeEmpty())
		Expect(accountRoleList.AccountRoleList).To(BeEmpty())
	})

	It("stops during the retry wait when the context is cancelled, without listing again",
		func(ctx SpecContext) {
			calls := 0
			cancellableCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			listErr := errors.New(listRoleTagsNoSuchEntityErr)
			started := time.Now()

			// Cancelling inside the first listing puts the helper into its wait with
			// an already-cancelled context, so the spec never waits out neverElapses.
			_, out, err := RetryListAccountRoleOnRoleTagsNotFound(cancellableCtx,
				func() (AccountRoleList, bytes.Buffer, error) {
					calls++
					cancel()
					return AccountRoleList{}, accountRoleRetryBuffer(listRoleTagsNoSuchEntityErr), listErr
				}, ListAccountRoleMaxAttempts, neverElapses)

			Expect(calls).To(Equal(1))
			Expect(err).To(MatchError(context.Canceled))
			Expect(err).To(MatchError(listErr))
			Expect(out.String()).To(Equal(listRoleTagsNoSuchEntityErr))
			Expect(time.Since(started)).To(BeNumerically("<", ListAccountRoleRetryDelay))
		})
})
