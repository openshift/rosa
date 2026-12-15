// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package rosacli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"time"

	"github.com/openshift/rosa/tests/utils/log"
)

// ListAccountRoleMaxAttempts is the total number of `rosa list account-roles`
// attempts made when the listing fails with the IAM ListRoleTags NoSuchEntity error.
const ListAccountRoleMaxAttempts = 3

// ListAccountRoleRetryDelay is the pause between those attempts.
const ListAccountRoleRetryDelay = 10 * time.Second

// isListRoleTagsNoSuchEntity reports whether out/err show IAM answering
// ListRoleTags with NoSuchEntity. `rosa list account-roles` enumerates every IAM
// role in the account and then reads each role's tags in a second call, so a role
// that IAM lists but then reports as not found fails the whole listing, including
// for roles the caller does not own. Observed causes are not established here; a
// re-list is enough to get past it. Both substrings are required: NoSuchEntity on
// its own also covers real failures such as a missing policy on CreateRole.
func isListRoleTagsNoSuchEntity(out bytes.Buffer, err error) bool {
	if err == nil {
		return false
	}
	combined := out.String() + "\n" + err.Error()
	return strings.Contains(combined, "ListRoleTags") &&
		strings.Contains(combined, "NoSuchEntity")
}

// waitBeforeRetry pauses for delay, or stops early and returns ctx.Err() when ctx
// is done first.
func waitBeforeRetry(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// RetryListAccountRoleOnRoleTagsNotFound calls list up to maxAttempts times while it
// fails with the IAM ListRoleTags NoSuchEntity error. Any other error, or a success,
// returns immediately. When every attempt hits that error the last list, output and
// error are returned unchanged, so the caller can report what actually failed.
// A maxAttempts below 1 is treated as 1.
//
// ctx is checked before each attempt and while waiting between attempts, so a
// cancelled or expired ctx stops further listings instead of sleeping out the delay.
// It does not interrupt a listing already running: list executes the CLI
// synchronously and takes no context. On cancellation the last list, output and an
// error joining the last list error with ctx.Err() are returned; while ctx stays
// active the attempt cap and the final-error behavior are unchanged.
// Modeled on config.RetryOnAWSRegionsCredentialError.
func RetryListAccountRoleOnRoleTagsNotFound(
	ctx context.Context,
	list func() (AccountRoleList, bytes.Buffer, error),
	maxAttempts int,
	delay time.Duration,
) (AccountRoleList, bytes.Buffer, error) {
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	var (
		accountRoleList AccountRoleList
		output          bytes.Buffer
		err             error
	)
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return accountRoleList, output, errors.Join(err, ctxErr)
		}
		accountRoleList, output, err = list()
		if !isListRoleTagsNoSuchEntity(output, err) {
			return accountRoleList, output, err
		}
		if attempt < maxAttempts {
			log.Logger.Infof(
				"IAM ListRoleTags reported a listed role as not found (attempt %d/%d), retrying in %s...",
				attempt, maxAttempts, delay,
			)
			if waitErr := waitBeforeRetry(ctx, delay); waitErr != nil {
				return accountRoleList, output, errors.Join(err, waitErr)
			}
		}
	}
	return accountRoleList, output, err
}
