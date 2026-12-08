// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

/*
Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

  http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package iamserviceaccount

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws/arn"
	cmv1 "github.com/openshift-online/ocm-sdk-go/clustersmgmt/v1"
	"github.com/spf13/cobra"

	"github.com/openshift/rosa/pkg/aws"
	"github.com/openshift/rosa/pkg/aws/rolebridge"
	rosaerrors "github.com/openshift/rosa/pkg/errors"
	"github.com/openshift/rosa/pkg/iamserviceaccount"
	"github.com/openshift/rosa/pkg/log"
	iamServiceAccountOpts "github.com/openshift/rosa/pkg/options/iamserviceaccount"
	"github.com/openshift/rosa/pkg/output"
	"github.com/openshift/rosa/pkg/reporter"
	"github.com/openshift/rosa/pkg/rosa"
)

func NewCreateIamServiceAccountCommand() *cobra.Command {
	cmd, options := iamServiceAccountOpts.BuildIamServiceAccountCreateCommandWithOptions()
	cmd.Run = rosa.DefaultRunner(rosa.RuntimeWithOCMAndAWS(), CreateIamServiceAccountRunner(options))
	return cmd
}

var Cmd = NewCreateIamServiceAccountCommand()

func CreateIamServiceAccountRunner(
	userOptions *iamServiceAccountOpts.CreateIamServiceAccountUserOptions,
) rosa.CommandRunner {
	return func(ctx context.Context, r *rosa.Runtime, cmd *cobra.Command, argv []string) (err error) {
		cluster := r.FetchCluster()

		// Validate cluster has STS enabled
		if cluster.AWS().STS().RoleARN() == "" {
			return fmt.Errorf("cluster '%s' is not an STS cluster", cluster.Name())
		}

		// Early feedback before any AWS API call (GetCreator, the OIDC
		// provider lookup); see "Intentional duplication" in
		// guidelines/workflow-conventions.md. CreateIAMServiceAccountRequest.
		// Validate() checks all of this again: pkg/iamserviceaccount may
		// eventually be called by something other than this CLI, so it must
		// not assume these checks already ran.
		//
		// Usage is shown only for the checks below where a required flag was
		// not supplied at all: that's the one case where reminding the
		// caller of the command's flags actually helps. A value that was
		// supplied but is malformed (an invalid ARN, an empty inline policy)
		// is explained by its own error message; showing the full flag list
		// alongside it reads as "your flags are wrong" when they aren't.
		if len(userOptions.ServiceAccountNames) == 0 {
			_ = cmd.Usage()
			return &rosaerrors.ValidationError{
				Field: "ServiceAccounts", Message: "at least one service account name is required",
			}
		}
		if len(userOptions.PolicyArns) == 0 && userOptions.InlinePolicy == "" {
			_ = cmd.Usage()
			return &rosaerrors.ValidationError{Message: "at least one policy ARN or inline policy must be specified"}
		}
		for i, policyARN := range userOptions.PolicyArns {
			if policyARN == "" {
				return &rosaerrors.ValidationError{
					Field:   "PolicyARNs",
					Message: fmt.Sprintf("policy ARN at index %d is empty", i),
				}
			}
			parsed, err := arn.Parse(policyARN)
			if err != nil {
				return &rosaerrors.ValidationError{
					Field:   "PolicyARNs",
					Message: fmt.Sprintf("policy ARN at index %d is invalid", i),
					Err:     err,
				}
			}
			if parsed.Service != "iam" || !strings.HasPrefix(parsed.Resource, "policy/") ||
				strings.HasSuffix(parsed.Resource, "/") {
				return &rosaerrors.ValidationError{
					Field:   "PolicyARNs",
					Message: fmt.Sprintf("policy ARN at index %d is not an IAM policy ARN", i),
				}
			}
		}
		if userOptions.RoleName == "" && len(userOptions.ServiceAccountNames) > 1 {
			_ = cmd.Usage()
			return &rosaerrors.ValidationError{
				Field:   "RoleName",
				Message: "role name is required when specifying multiple service accounts",
			}
		}

		// nil means "no inline policy requested," which must be decided by
		// whether the flag was provided, not by what it resolves to: a
		// file:// reference that resolves to empty content is a request for
		// an (invalid) empty inline policy, not the absence of one. Checked
		// here, before any AWS call, as well as in domain validation; see
		// "Intentional duplication" in guidelines/workflow-conventions.md.
		var inlinePolicy *string
		if userOptions.InlinePolicy != "" {
			resolved, err := resolveInlinePolicy(userOptions.InlinePolicy)
			if err != nil {
				return err
			}
			if resolved == "" {
				return &rosaerrors.ValidationError{
					Field: "InlinePolicy", Message: "inline policy must not be empty when provided",
				}
			}
			if !json.Valid([]byte(resolved)) {
				return &rosaerrors.ValidationError{
					Field: "InlinePolicy", Message: "inline policy must be valid JSON",
				}
			}
			inlinePolicy = &resolved
		}

		// Get AWS creator information to determine partition for FedRAMP
		creator, err := r.AWSClient.GetCreator()
		if err != nil {
			return fmt.Errorf("failed to get AWS creator information: %w", err)
		}

		serviceAccounts := make([]iamserviceaccount.ServiceAccountIdentifier, len(userOptions.ServiceAccountNames))
		for i, name := range userOptions.ServiceAccountNames {
			serviceAccounts[i] = iamserviceaccount.ServiceAccountIdentifier{
				Name:      name,
				Namespace: userOptions.Namespace,
			}
		}

		oidcProviderARN, err := getOIDCProviderARN(r, cluster)
		if err != nil {
			return fmt.Errorf("failed to get OIDC provider ARN: %w", err)
		}

		req := iamserviceaccount.CreateIAMServiceAccountRequest{
			ClusterName:         cluster.Name(),
			OIDCProviderARN:     oidcProviderARN,
			ServiceAccounts:     serviceAccounts,
			RoleName:            nilIfEmpty(userOptions.RoleName),
			PolicyARNs:          userOptions.PolicyArns,
			InlinePolicy:        inlinePolicy,
			PermissionsBoundary: nilIfEmpty(userOptions.PermissionsBoundary),
			Path:                nilIfEmpty(userOptions.Path),
			AccountID:           creator.AccountID,
			Partition:           creator.Partition,
			IsGovcloud:          creator.IsGovcloud,
		}

		// Attach a contextual field to the structured logger so every log
		// record the workflow emits below is scoped to this invocation,
		// without the workflow needing a reporter.Logger parameter or a
		// CLI-specific adapter. See guidelines/structured-logging.md.
		// DefaultRunner already attached "command" to ctx.
		ctx = log.WithLogger(ctx, log.FromContext(ctx).With("cluster", cluster.Name()))

		// EnsureRole/AttachRolePolicy still take a reporter.Logger parameter
		// directly and call Infof unconditionally on success (the legacy
		// pattern guidelines/structured-logging.md's migration path
		// describes). Under --output json/yaml that would print plain text
		// to stdout ahead of the JSON result below, so route those calls to
		// a discard reporter in that mode instead of r.Reporter.
		roleReporter := r.Reporter
		if output.HasFlag() {
			roleReporter = discardReporter{}
		}
		adapter := rolebridge.New(r.AWSClient, roleReporter)
		// AttachRolePolicy's own reporter.Infof call (pkg/aws/policies.go)
		// would otherwise duplicate the observer.Progress event below for
		// the same step, so AttachRolePolicy alone gets a discard reporter
		// here. EnsureRole keeps roleReporter unchanged via the embedded
		// adapter: its trust-policy message has no Progress equivalent.
		client := attachPolicyQuietly{
			CreateIAMServiceAccountClient: adapter,
			awsClient:                     r.AWSClient,
		}
		observer := reporter.NewObserver(roleReporter)
		service := &iamserviceaccount.Service{}
		result, err := service.CreateIAMServiceAccount(ctx, client, observer, req)
		if err != nil {
			return err
		}

		if output.HasFlag() {
			if err := output.Print(result); err != nil {
				return fmt.Errorf("failed to print IAM service account result: %w", err)
			}
			return nil
		}

		r.Reporter.Infof("Created IAM role '%s' with ARN '%s' using OIDC '%s'",
			result.RoleName, result.RoleARN, oidcProviderARN)

		return nil
	}
}

// attachPolicyQuietly overrides AttachRolePolicy to call aws.Client directly
// with a discard reporter, instead of the embedded
// CreateIAMServiceAccountClient's own reporter, so
// pkg/aws/policies.go's "Attached policy..." message doesn't duplicate the
// observer.Progress event create.go already emits for the same step.
// EnsureRole and PutRolePolicy are unaffected, served by the embedded client.
// It calls awsClient directly rather than wrapping it in a second
// rolebridge.Client, since rolebridge would only ever be used for this one
// method here.
type attachPolicyQuietly struct {
	iamserviceaccount.CreateIAMServiceAccountClient
	awsClient aws.Client
}

func (a attachPolicyQuietly) AttachRolePolicy(_ context.Context, roleName, policyARN string) error {
	return a.awsClient.AttachRolePolicy(discardReporter{}, roleName, policyARN)
}

// discardReporter is a reporter.Logger that silences every call. It is
// passed to rolebridge in place of r.Reporter when --output json/yaml is
// set, so legacy pkg/aws methods that still take a reporter.Logger
// parameter directly (see guidelines/structured-logging.md's migration
// path) cannot print to stdout ahead of the JSON/YAML result.
type discardReporter struct{}

func (discardReporter) Debugf(string, ...any) {}
func (discardReporter) Infof(string, ...any)  {}
func (discardReporter) Warnf(string, ...any)  {}
func (discardReporter) IsTerminal() bool      { return false }
func (discardReporter) Errorf(format string, args ...any) error {
	return fmt.Errorf(format, args...)
}

// resolveInlinePolicy returns the inline policy document, reading it from
// disk when raw is a file:// reference. raw must be non-empty.
func resolveInlinePolicy(raw string) (string, error) {
	policyPath, ok := strings.CutPrefix(raw, "file://")
	if !ok {
		return raw, nil
	}
	policyBytes, err := os.ReadFile(policyPath)
	if err != nil {
		return "", fmt.Errorf("failed to read policy file '%s': %w", policyPath, err)
	}
	return string(policyBytes), nil
}

// nilIfEmpty converts a CLI option's zero-value string into a nil pointer,
// matching CreateIAMServiceAccountRequest's "not provided" representation
// for optional fields.
func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func getOIDCProviderARN(r *rosa.Runtime, cluster *cmv1.Cluster) (string, error) {
	oidcConfigEndpointUrl, ok := cluster.AWS().STS().GetOIDCEndpointURL()
	if oidcConfigEndpointUrl == "" || !ok {
		return "", fmt.Errorf("cluster with ID '%s' does not have an OIDC configuration", cluster.ID())
	}

	providerArn, err := r.AWSClient.GetOpenIDConnectProviderByOidcEndpointUrl(oidcConfigEndpointUrl)
	if err != nil {
		return "", fmt.Errorf("failed to get OIDC provider for cluster with ID '%s': %w", cluster.ID(), err)
	}
	if providerArn == "" {
		return "", fmt.Errorf("no OIDC provider found for cluster with ID '%s'", cluster.ID())
	}

	return providerArn, nil
}
