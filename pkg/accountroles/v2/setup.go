// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package v2

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/wait"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"

	rosaerrors "github.com/openshift/rosa/pkg/errors"
)

const installerSuffix = "-HCP-ROSA-Installer-Role"

var (
	prefixRE    = regexp.MustCompile(`^[A-Za-z0-9_+=,.@-]+$`)
	accountIDRE = regexp.MustCompile(`^[0-9]{12}$`)
	pathRE      = regexp.MustCompile(`^(/|/[\x21-\x7e]+/)$`)
)

// SetupClient provides the account-access operations used by installer setup.
type SetupClient interface {
	Initialize(context.Context, InitializeAWSAccountAccessRequest) (*AWSAccountAccessResponse, error)
	Configuration(context.Context) (*InstallerRoleConfigResponse, error)
	Complete(context.Context, ValidateAWSAccountAccessRequest) (*AWSAccountAccessResponse, error)
}

// InstallerIAMClient contains only the context-aware IAM calls this workflow needs.
type InstallerIAMClient interface {
	GetRole(context.Context, *iam.GetRoleInput, ...func(*iam.Options)) (*iam.GetRoleOutput, error)
	CreateRole(context.Context, *iam.CreateRoleInput, ...func(*iam.Options)) (*iam.CreateRoleOutput, error)
	UpdateAssumeRolePolicy(context.Context, *iam.UpdateAssumeRolePolicyInput,
		...func(*iam.Options)) (*iam.UpdateAssumeRolePolicyOutput, error)
	ListAttachedRolePolicies(context.Context, *iam.ListAttachedRolePoliciesInput,
		...func(*iam.Options)) (*iam.ListAttachedRolePoliciesOutput, error)
	AttachRolePolicy(context.Context, *iam.AttachRolePolicyInput,
		...func(*iam.Options)) (*iam.AttachRolePolicyOutput, error)
	TagRole(context.Context, *iam.TagRoleInput, ...func(*iam.Options)) (*iam.TagRoleOutput, error)
}

// PrepareInstallerRoleRequest contains the selected role and verified caller account.
type PrepareInstallerRoleRequest struct {
	Prefix    string
	Path      string
	AccountID string
	Partition string
}

// Validate checks the role selection before any service calls.
func (r PrepareInstallerRoleRequest) Validate() error {
	if !prefixRE.MatchString(r.Prefix) || len(r.Prefix)+len(installerSuffix) > 64 {
		return &rosaerrors.ValidationError{Field: "Prefix", Message: fmt.Sprintf(
			"prefix must use IAM role-name characters and contain at most %d characters", 64-len(installerSuffix))}
	}
	if len(r.Path) > 512 || !pathRE.MatchString(r.Path) {
		return &rosaerrors.ValidationError{Field: "Path",
			Message: "IAM path must begin and end with /, with at most 512 printable ASCII characters"}
	}
	if !accountIDRE.MatchString(r.AccountID) || r.Partition == "" {
		return &rosaerrors.ValidationError{Message: "verified AWS account and partition are required"}
	}
	return nil
}

// InstallerRolePlan exposes the proposed IAM changes for caller confirmation.
// The workflow re-reads IAM before applying this plan.
type InstallerRolePlan struct {
	Configuration InstallerRoleConfigResponse
	Create        bool
	TrustPolicy   string
	TrustChanged  bool
}

// PrepareInstallerRole initializes setup and checks compatibility without changing IAM.
func PrepareInstallerRole(ctx context.Context, setup SetupClient, client InstallerIAMClient,
	request PrepareInstallerRoleRequest) (*InstallerRolePlan, error) {
	if err := request.Validate(); err != nil {
		return nil, err
	}
	assignment, err := setup.Initialize(ctx, InitializeAWSAccountAccessRequest{Prefix: request.Prefix, Path: request.Path})
	if err != nil {
		return nil, fmt.Errorf("failed to initialize account access: %w", err)
	}
	config, err := setup.Configuration(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to retrieve installer configuration: %w", err)
	}
	if err = validateConfiguration(request, assignment, config); err != nil {
		return nil, err
	}
	role, err := readRole(ctx, client, config.RoleName)
	if err != nil {
		return nil, err
	}
	plan := &InstallerRolePlan{
		Configuration: *config, Create: role == nil, TrustPolicy: string(config.TrustPolicy), TrustChanged: true,
	}
	if role != nil {
		if err = compatibleRole(role, config); err != nil {
			return nil, err
		}
		plan.TrustPolicy, plan.TrustChanged, err = mergeTrust(
			aws.ToString(role.AssumeRolePolicyDocument), config.JumpRoleARN, config.AccountID)
		if err != nil {
			return nil, fmt.Errorf("role %q is incompatible: %w", config.RoleName, err)
		}
	}
	return plan, nil
}

func validateConfiguration(request PrepareInstallerRoleRequest, assignment *AWSAccountAccessResponse,
	config *InstallerRoleConfigResponse) error {
	if assignment == nil || assignment.AssignmentID == "" || assignment.ResourceVersion == "" {
		return fmt.Errorf("account-access initialization response is missing assignmentId or resourceVersion")
	}
	if assignment.State != "Pending" && assignment.State != "Ready" {
		return fmt.Errorf("unexpected account-access assignment state %q", assignment.State)
	}
	if config == nil || config.EnvironmentID == "" || config.ConfigurationRevision == "" {
		return fmt.Errorf("installer configuration is missing environmentId or configurationRevision")
	}
	if config.Assignment != *assignment {
		return fmt.Errorf("account-access assignment changed between initialization and configuration; retry setup")
	}
	expectedName := request.Prefix + installerSuffix
	expectedARN := fmt.Sprintf("arn:%s:iam::%s:role%s%s", request.Partition, request.AccountID, request.Path, expectedName)
	if config.AccountID != request.AccountID || config.ExternalID != request.AccountID ||
		config.RoleName != expectedName || config.Path != request.Path || config.InstallerRoleARN != expectedARN {
		return fmt.Errorf("installer configuration does not match the verified AWS account and selected role")
	}
	jump, err := arn.Parse(config.JumpRoleARN)
	if err != nil || jump.Partition != request.Partition || jump.Service != "iam" || jump.Region != "" ||
		!accountIDRE.MatchString(jump.AccountID) || !strings.HasPrefix(jump.Resource, "role/") ||
		strings.ContainsAny(jump.Resource, "*?") {
		return fmt.Errorf("invalid configured jump-role ARN")
	}
	expectedPolicy := fmt.Sprintf("arn:%s:iam::aws:policy/service-role/ROSAInstallerPolicy", request.Partition)
	if config.InstallerManagedPolicyARN != expectedPolicy {
		return fmt.Errorf("unexpected installer managed-policy ARN")
	}
	if config.RequiredTags["red-hat-managed"] != "true" || config.RequiredTags["seaplane-access"] != "true" {
		return fmt.Errorf("installer configuration is missing shared managed/access tags")
	}
	_, changed, err := mergeTrust(string(config.TrustPolicy), config.JumpRoleARN, config.AccountID)
	if err != nil || changed {
		return fmt.Errorf("configured trust must explicitly require the account-ID ExternalId for the jump role")
	}
	return nil
}

func readRole(ctx context.Context, client InstallerIAMClient, name string) (*iamtypes.Role, error) {
	result, err := client.GetRole(ctx, &iam.GetRoleInput{RoleName: aws.String(name)})
	if err != nil {
		var missing *iamtypes.NoSuchEntityException
		if errors.As(err, &missing) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to read installer role %q: %w", name, err)
	}
	if result == nil || result.Role == nil {
		return nil, fmt.Errorf("IAM returned no installer role")
	}
	return result.Role, nil
}

func compatibleRole(role *iamtypes.Role, config *InstallerRoleConfigResponse) error {
	if aws.ToString(role.Arn) != config.InstallerRoleARN || aws.ToString(role.Path) != config.Path {
		return fmt.Errorf("installer role %q already exists with a different ARN or path", config.RoleName)
	}
	tags := map[string]string{}
	for _, tag := range role.Tags {
		tags[aws.ToString(tag.Key)] = aws.ToString(tag.Value)
	}
	if tags["red-hat-managed"] != "true" || tags["seaplane-access"] != "true" {
		return fmt.Errorf("installer role %q is not a compatible managed role", config.RoleName)
	}
	for key, value := range config.RequiredTags {
		if existing, ok := tags[key]; ok && existing != value {
			return fmt.Errorf("installer role %q has an incompatible tag %q", config.RoleName, key)
		}
	}
	return nil
}

// ApplyInstallerRole creates or reconciles a confirmed plan and waits for Ready.
// Existing boundaries and unrelated tags, policies and trust are preserved.
func ApplyInstallerRole(ctx context.Context, setup SetupClient, client InstallerIAMClient,
	plan *InstallerRolePlan) (*AWSAccountAccessResponse, error) {
	config := &plan.Configuration
	if err := ensureInstallerRole(ctx, client, config); err != nil {
		return nil, err
	}
	attached, err := installerPolicyAttached(ctx, client, config)
	if err != nil {
		return nil, err
	}
	if !attached {
		_, err = client.AttachRolePolicy(ctx, &iam.AttachRolePolicyInput{
			RoleName: aws.String(config.RoleName), PolicyArn: aws.String(config.InstallerManagedPolicyARN),
		})
		if err != nil {
			return nil, fmt.Errorf("failed to attach installer policy: %w", err)
		}
	}
	_, err = client.TagRole(ctx, &iam.TagRoleInput{
		RoleName: aws.String(config.RoleName), Tags: iamTags(config.RequiredTags),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to tag installer role: %w", err)
	}
	return completeSetup(ctx, setup, config, 2*time.Second, 2*time.Minute)
}

func ensureInstallerRole(ctx context.Context, client InstallerIAMClient, config *InstallerRoleConfigResponse) error {
	role, err := readRole(ctx, client, config.RoleName)
	if err != nil {
		return err
	}
	if role == nil {
		_, err = client.CreateRole(ctx, &iam.CreateRoleInput{
			RoleName: aws.String(config.RoleName), Path: aws.String(config.Path),
			AssumeRolePolicyDocument: aws.String(string(config.TrustPolicy)), Tags: iamTags(config.RequiredTags)})
		if err == nil {
			return nil
		}
		var exists *iamtypes.EntityAlreadyExistsException
		if !errors.As(err, &exists) {
			return fmt.Errorf("failed to create installer role: %w", err)
		}
		// A concurrent create must pass the same checks as any other existing role.
		role, err = readRole(ctx, client, config.RoleName)
		if err != nil {
			return err
		}
		if role == nil {
			return fmt.Errorf("installer role creation conflicted but read-back found no role; retry setup")
		}
	}
	if err = compatibleRole(role, config); err != nil {
		return err
	}
	merged, changed, err := mergeTrust(aws.ToString(role.AssumeRolePolicyDocument), config.JumpRoleARN, config.AccountID)
	if err != nil {
		return fmt.Errorf("incompatible installer trust: %w", err)
	}
	if !changed {
		return nil
	}
	_, err = client.UpdateAssumeRolePolicy(ctx, &iam.UpdateAssumeRolePolicyInput{
		RoleName: aws.String(config.RoleName), PolicyDocument: aws.String(merged),
	})
	if err != nil {
		return fmt.Errorf("failed to update installer trust: %w", err)
	}
	// IAM replaces the entire document. Verify all preserved statements as well as
	// this environment's trust; bounded polling tolerates IAM read propagation.
	err = wait.PollUntilContextTimeout(ctx, time.Second, 30*time.Second, true, func(ctx context.Context) (bool, error) {
		updated, readErr := readRole(ctx, client, config.RoleName)
		if readErr != nil {
			return false, readErr
		}
		return updated != nil && sameTrust(merged, aws.ToString(updated.AssumeRolePolicyDocument)), nil
	})
	if err != nil {
		return fmt.Errorf("failed to verify updated installer trust: %w", err)
	}
	return nil
}

func installerPolicyAttached(ctx context.Context, client InstallerIAMClient,
	config *InstallerRoleConfigResponse) (bool, error) {
	var marker *string
	for {
		result, err := client.ListAttachedRolePolicies(ctx, &iam.ListAttachedRolePoliciesInput{
			RoleName: aws.String(config.RoleName), Marker: marker,
		})
		if err != nil {
			return false, fmt.Errorf("failed to list installer policies: %w", err)
		}
		for _, policy := range result.AttachedPolicies {
			if aws.ToString(policy.PolicyArn) == config.InstallerManagedPolicyARN {
				return true, nil
			}
		}
		if !result.IsTruncated {
			return false, nil
		}
		if result.Marker == nil || aws.ToString(result.Marker) == aws.ToString(marker) {
			return false, fmt.Errorf("IAM returned an invalid attached-policy pagination marker")
		}
		marker = result.Marker
	}
}

func iamTags(tags map[string]string) []iamtypes.Tag {
	keys := make([]string, 0, len(tags))
	for key := range tags {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := make([]iamtypes.Tag, 0, len(keys))
	for _, key := range keys {
		result = append(result, iamtypes.Tag{Key: aws.String(key), Value: aws.String(tags[key])})
	}
	return result
}

func completeSetup(ctx context.Context, setup SetupClient, config *InstallerRoleConfigResponse,
	interval, timeout time.Duration) (*AWSAccountAccessResponse, error) {
	request := ValidateAWSAccountAccessRequest{
		AssignmentID: config.Assignment.AssignmentID, ResourceVersion: config.Assignment.ResourceVersion,
		ConfigurationRevision: config.ConfigurationRevision}
	var result *AWSAccountAccessResponse
	var lastErr error
	expectedEnvironment := config.EnvironmentID
	expectedConfigurationRevision := config.ConfigurationRevision
	err := wait.PollUntilContextTimeout(ctx, interval, timeout, true, func(ctx context.Context) (bool, error) {
		var err error
		result, err = setup.Complete(ctx, request)
		if err != nil {
			lastErr = err
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			// Validation can race IAM propagation. Identity, selection/configuration
			// conflicts and other client errors must be reported immediately.
			var status apierrors.APIStatus
			if errors.As(err, &status) {
				code := status.Status().Code
				if code == 422 || code == 429 || code >= 500 {
					// A failed revalidation of Ready can move the assignment to Pending
					// with a fresh resource version. GET that version before another PUT.
					current, readErr := setup.Configuration(ctx)
					if readErr != nil {
						return false, readErr
					}
					if current == nil || current.Assignment.AssignmentID != request.AssignmentID ||
						current.Assignment.ResourceVersion == "" || current.EnvironmentID != expectedEnvironment ||
						current.ConfigurationRevision != expectedConfigurationRevision {
						return false, fmt.Errorf("account-access configuration changed during validation; retry setup")
					}
					request.ResourceVersion = current.Assignment.ResourceVersion
					return false, nil
				}
			}
			return false, err
		}
		if result == nil || result.AssignmentID != request.AssignmentID ||
			result.ResourceVersion == "" || result.State != "Ready" {
			return false, fmt.Errorf("setup completion did not return the expected Ready assignment")
		}
		return true, nil
	})
	if err != nil {
		if lastErr != nil && !errors.Is(err, lastErr) {
			err = errors.Join(err, lastErr)
		}
		return nil, fmt.Errorf("failed to validate installer role: %w", err)
	}
	return result, nil
}
