// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/util/wait"

	"github.com/openshift/rosa/tests/utils/log"
)

const (
	// idpLeaseConflictReason is the reason a Classic cluster returns, as part of a
	// CLUSTERS-MGMT-409, while a previous IDP update is still being applied. The
	// condition clears on its own, so the operation only needs to be repeated until
	// that update has settled.
	idpLeaseConflictReason = "another idp update in progress"

	// idpConflictErrorCode is the clusters-mgmt error code for every HTTP 409, so it
	// identifies a conflict but not which one.
	idpConflictErrorCode = "clusters-mgmt-409"

	// idpLeaseConflictMarker is the part of idpLeaseConflictReason that tells the lease
	// conflict apart from the permanent 409s. Matching it alongside idpConflictErrorCode
	// keeps a reworded lease message retryable without ever retrying a conflict that
	// repeating cannot resolve, such as creating an IDP whose name is already taken.
	idpLeaseConflictMarker = "in progress"

	// adminGroupUserMissingReason is the stable part of the reason `rosa delete admin`
	// reports once the cluster-admin user is no longer in its group.
	adminGroupUserMissingReason = "does not exist on group 'cluster-admins'"

	// adminDeletedMessage is what `rosa delete admin` prints when it removes the admin
	// itself.
	adminDeletedMessage = "admin user 'cluster-admin' has been deleted"

	// adminIDPDeletedMessage is what `rosa delete idp cluster-admin` prints, which is
	// how the admin is removed when the deletion has to be finished by deleting the
	// identity provider that still holds the user.
	adminIDPDeletedMessage = "successfully deleted identity provider 'cluster-admin'"
)

// ClusterAdminIDPName is the identity provider `rosa create admin` creates to hold the
// cluster-admin user.
const ClusterAdminIDPName = "cluster-admin"

// Retry knobs. They are variables rather than constants only so the unit tests can
// shorten them; production callers always use these values.
var (
	// idpConflictRetryInterval is the delay between two attempts.
	idpConflictRetryInterval = 30 * time.Second
	// idpConflictRetryTimeout is the total budget for all attempts together.
	idpConflictRetryTimeout = 10 * time.Minute
)

// SetIDPConflictRetryForTest shortens the retry knobs and returns their previous
// values, so a unit test in another package can exercise the retry without waiting the
// production 30s/10m. Tests must restore the previous values, and must not run in
// parallel while the knobs are changed. Never call this from a spec that talks to a
// real cluster.
func SetIDPConflictRetryForTest(interval time.Duration, timeout time.Duration) (
	previousInterval time.Duration, previousTimeout time.Duration) {
	previousInterval, previousTimeout = idpConflictRetryInterval, idpConflictRetryTimeout
	idpConflictRetryInterval, idpConflictRetryTimeout = interval, timeout
	return previousInterval, previousTimeout
}

// isIDPLeaseConflict reports whether out/err indicate the transient IDP lease
// conflict described in idpLeaseConflictReason. Both are inspected because the rosa
// runner reports a failure through the error and through the captured output.
func isIDPLeaseConflict(out bytes.Buffer, err error) bool {
	combined := out.String()
	if err != nil {
		combined += "\n" + err.Error()
	}
	return isIDPLeaseConflictText(combined)
}

// isIDPLeaseConflictText reports whether text carries the IDP lease conflict.
// Anything else, a permanent conflict included, is left for the caller to report.
func isIDPLeaseConflictText(text string) bool {
	normalized := normalizeConflictText(text)
	if strings.Contains(normalized, idpLeaseConflictReason) {
		return true
	}
	return strings.Contains(normalized, idpConflictErrorCode) &&
		strings.Contains(normalized, idpLeaseConflictMarker)
}

// isAdminGroupUserMissing reports whether out/err say the cluster-admin user is no
// longer in its group, which is how a `rosa delete admin` that an earlier IDP lease
// conflict left half finished reports itself.
func isAdminGroupUserMissing(out bytes.Buffer, err error) bool {
	combined := out.String()
	if err != nil {
		combined += "\n" + err.Error()
	}
	return strings.Contains(normalizeConflictText(combined), adminGroupUserMissingReason)
}

// AdminDeletionReported reports whether text shows the cluster-admin user is gone,
// either because `rosa delete admin` removed it or because the deletion had to be
// finished by removing the identity provider that held it. Specs assert on this rather
// than on one fixed message, since both outcomes leave the cluster in the same state.
func AdminDeletionReported(text string) bool {
	normalized := normalizeConflictText(text)
	return strings.Contains(normalized, adminDeletedMessage) ||
		strings.Contains(normalized, adminIDPDeletedMessage)
}

// normalizeConflictText lowercases text and collapses every run of whitespace into a
// single space. The CLI wraps long reasons over several lines, so a line break can fall
// in the middle of the text being matched.
func normalizeConflictText(text string) string {
	return strings.ToLower(strings.Join(strings.Fields(text), " "))
}

// RetryOnIDPConflict retries fn while it fails with the transient IDP lease
// conflict: the first attempt is immediate, further attempts follow at most every
// idpConflictRetryInterval until idpConflictRetryTimeout is spent. The interval is
// not sliding, so an attempt that runs longer than the interval is followed
// immediately by the next one. Any other result, success or failure, is returned
// straight away, so validation errors and permanent conflicts are not delayed. When
// the budget runs out the last output and the last error are returned, not a context
// error, so the caller reports the conflict it was waiting on. operation names the
// command for the retry log.
//
// The budget bounds when a further attempt may start, not how long a single call may
// run. fn takes no context, and the rosacli runner builds every command with
// exec.Command rather than exec.CommandContext, so it exposes no way to cancel a
// command already in flight; such a call is bounded by the Ginkgo suite timeout
// instead. A command that hangs past the budget therefore finishes on its own and its
// result is returned, rather than being interrupted here.
func RetryOnIDPConflict(operation string, fn func() (bytes.Buffer, error)) (bytes.Buffer, error) {
	return retryOnIDPConflict(operation, fn, nil)
}

// RetryOnIDPConflictWithAdminRecovery is RetryOnIDPConflict for `rosa delete admin`,
// which needs one extra step to recover from the conflict.
//
// The command removes the cluster-admin user from its group before it touches the
// identity provider, and never puts it back. A lease conflict on the provider step
// therefore leaves the deletion half finished, and every later attempt stops with
// adminGroupUserMissingReason instead of the conflict. Re-adding the membership is not
// possible from the CLI, because `rosa grant user` rejects the reserved cluster-admin
// username. So, once a conflict has been seen in this call, that reason triggers
// deleteIDP, which removes the cluster-admin identity provider still holding the user.
// That is the same end state the command reaches on its own once the provider has no
// users left, so the deletion completes rather than failing.
//
// Deleting an identity provider is destructive, so canRecover gates it: it is asked,
// on the attempt that would recover, whether the provider about to be removed really is
// the one holding the admin and nothing else. When it says no, the original error is
// returned untouched together with the reason, and nothing is deleted.
//
// deleteIDP must be a single attempt with no retry of its own, so that this call's
// deadline is the only one in play; a lease conflict from it is retried here, inside
// the budget this call started with. The returned output is the deletion attempt's own
// output followed by deleteIDP's, so the caller sees both commands' real messages and
// no invented ones. A missing membership without an earlier conflict in the same call
// is returned untouched on the first attempt, which keeps a genuinely absent admin fast
// to report, and a deleteIDP that itself reports the missing membership is returned
// rather than retried, since repeating it cannot help.
func RetryOnIDPConflictWithAdminRecovery(
	operation string,
	clusterID string,
	deleteAdmin func() (bytes.Buffer, error),
	canRecover func() (bool, string),
	deleteIDP func() (bytes.Buffer, error),
) (bytes.Buffer, error) {
	return retryOnIDPConflict(operation, deleteAdmin, &adminIDPRecovery{
		clusterID:  clusterID,
		canRecover: canRecover,
		deleteIDP:  deleteIDP,
	})
}

// adminIDPRecovery completes a `rosa delete admin` that a lease conflict left half
// finished. A nil recovery means the caller wants plain retry behavior.
type adminIDPRecovery struct {
	clusterID string
	// canRecover reports whether deleting the cluster-admin identity provider is safe
	// right now, and when it is not, why not.
	canRecover func() (bool, string)
	// deleteIDP removes that provider in a single attempt, without retrying.
	deleteIDP func() (bytes.Buffer, error)
}

func retryOnIDPConflict(
	operation string,
	fn func() (bytes.Buffer, error),
	recovery *adminIDPRecovery,
) (bytes.Buffer, error) {
	var (
		out         bytes.Buffer
		err         error
		attempt     int
		sawConflict bool
	)
	started := time.Now()

	pollErr := wait.PollUntilContextTimeout(
		context.Background(),
		idpConflictRetryInterval,
		idpConflictRetryTimeout,
		true,
		func(ctx context.Context) (bool, error) {
			attempt++
			out, err = fn()
			if err == nil {
				return true, nil
			}
			if isIDPLeaseConflict(out, err) {
				sawConflict = true
				logConflictRetry(operation, attempt, started)
				return false, nil
			}
			if recovery == nil || !sawConflict || !isAdminGroupUserMissing(out, err) {
				return false, err
			}

			if safe, reason := recovery.canRecover(); !safe {
				log.Logger.Errorf(
					"Not finishing %s by deleting the '%s' identity provider on cluster '%s': %s. "+
						"Returning the original error and leaving the cluster untouched",
					operation,
					ClusterAdminIDPName,
					recovery.clusterID,
					reason,
				)
				return false, err
			}

			// The safety check talks to the cluster, so the budget can run out while it
			// is in flight. Starting a destructive delete past the deadline would act
			// outside the window the caller allowed, so stop here and report the last
			// error instead.
			if ctxErr := ctx.Err(); ctxErr != nil {
				log.Logger.Errorf(
					"Not finishing %s by deleting the '%s' identity provider on cluster '%s': the %s budget "+
						"ran out before the deletion could start. Returning the last error and leaving the "+
						"cluster untouched",
					operation,
					ClusterAdminIDPName,
					recovery.clusterID,
					idpConflictRetryTimeout,
				)
				return false, err
			}

			log.Logger.Infof(
				"Admin group membership already removed on cluster '%s' by an earlier attempt that hit an "+
					"IDP lease conflict (attempt %d, elapsed %s): deleting the '%s' identity provider to "+
					"finish the deletion",
				recovery.clusterID,
				attempt,
				time.Since(started).Round(time.Second),
				ClusterAdminIDPName,
			)
			recoveryOut, recoveryErr := recovery.deleteIDP()
			out = joinOutputs(out, recoveryOut)
			err = recoveryErr
			if recoveryErr == nil {
				return true, nil
			}
			if isAdminGroupUserMissing(recoveryOut, recoveryErr) {
				log.Logger.Errorf(
					"Deleting the '%s' identity provider on cluster '%s' also reported the missing group "+
						"membership, so the deletion cannot be finished here and manual cleanup may be needed",
					ClusterAdminIDPName,
					recovery.clusterID,
				)
				return false, recoveryErr
			}
			if isIDPLeaseConflict(recoveryOut, recoveryErr) {
				logConflictRetry(
					fmt.Sprintf("the '%s' identity provider deletion recovering %s", ClusterAdminIDPName, operation),
					attempt,
					started,
				)
				return false, nil
			}
			return false, recoveryErr
		},
	)
	// pollErr is deliberately not returned: on success it is nil, on a non-retryable
	// failure it is the error already captured in err, and on timeout it is a context
	// error that would hide the conflict the caller needs to see.
	if wait.Interrupted(pollErr) {
		log.Logger.Errorf(
			"IDP lease conflict on %s still present after %d attempts over %s: reporting the last error",
			operation,
			attempt,
			time.Since(started).Round(time.Second),
		)
		if recovery != nil && sawConflict && isAdminGroupUserMissing(out, err) {
			log.Logger.Errorf(
				"The '%s' identity provider on cluster '%s' may still hold the cluster-admin user",
				ClusterAdminIDPName,
				recovery.clusterID,
			)
		}
	}
	return out, err
}

func logConflictRetry(operation string, attempt int, started time.Time) {
	log.Logger.Infof(
		"IDP lease conflict on %s (attempt %d, elapsed %s of %s): next attempt in up to %s",
		operation,
		attempt,
		time.Since(started).Round(time.Second),
		idpConflictRetryTimeout,
		idpConflictRetryInterval,
	)
}

// joinOutputs returns first followed by second, separated by a newline when first does
// not already end with one, so both commands' messages survive in the returned output.
func joinOutputs(first bytes.Buffer, second bytes.Buffer) bytes.Buffer {
	firstText := first.String()
	secondText := second.String()
	switch {
	case firstText == "":
		return *bytes.NewBufferString(secondText)
	case secondText == "":
		return *bytes.NewBufferString(firstText)
	case strings.HasSuffix(firstText, "\n"):
		return *bytes.NewBufferString(firstText + secondText)
	default:
		return *bytes.NewBufferString(firstText + "\n" + secondText)
	}
}
