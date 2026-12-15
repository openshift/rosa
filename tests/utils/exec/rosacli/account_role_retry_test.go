// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package rosacli

import (
	"bytes"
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
	var out bytes.Buffer
	out.WriteString(content)
	return out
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

	It("returns on the first attempt when the listing succeeds", func() {
		calls := 0
		expected := accountRoleRetryList("test-prefix-HCP-ROSA-Installer-Role")

		accountRoleList, out, err := RetryListAccountRoleOnRoleTagsNotFound(
			func() (AccountRoleList, bytes.Buffer, error) {
				calls++
				return expected, accountRoleRetryBuffer("listed"), nil
			}, ListAccountRoleMaxAttempts, retryDelay)

		Expect(err).ToNot(HaveOccurred())
		Expect(accountRoleList).To(Equal(expected))
		Expect(out.String()).To(Equal("listed"))
		Expect(calls).To(Equal(1))
	})

	It("retries the listing and returns the later success", func() {
		calls := 0
		expected := accountRoleRetryList("test-prefix-HCP-ROSA-Installer-Role")

		accountRoleList, out, err := RetryListAccountRoleOnRoleTagsNotFound(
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

	It("stops after the attempt cap and returns the last error", func() {
		calls := 0

		accountRoleList, out, err := RetryListAccountRoleOnRoleTagsNotFound(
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

	It("returns immediately on an error it does not match", func() {
		calls := 0
		expectedErr := errors.New(createRoleNoSuchEntityErr)

		_, out, err := RetryListAccountRoleOnRoleTagsNotFound(
			func() (AccountRoleList, bytes.Buffer, error) {
				calls++
				return AccountRoleList{}, accountRoleRetryBuffer(createRoleNoSuchEntityErr), expectedErr
			}, ListAccountRoleMaxAttempts, retryDelay)

		Expect(err).To(MatchError(expectedErr))
		Expect(out.String()).To(Equal(createRoleNoSuchEntityErr))
		Expect(calls).To(Equal(1))
	})

	It("makes a single attempt when the cap is below one", func() {
		calls := 0
		expectedErr := errors.New(listRoleTagsNoSuchEntityErr)

		_, _, err := RetryListAccountRoleOnRoleTagsNotFound(
			func() (AccountRoleList, bytes.Buffer, error) {
				calls++
				return AccountRoleList{}, accountRoleRetryBuffer(listRoleTagsNoSuchEntityErr), expectedErr
			}, 0, retryDelay)

		Expect(err).To(MatchError(expectedErr))
		Expect(calls).To(Equal(1))
	})
})
