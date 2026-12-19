// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package accountroles

import (
	"context"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/spf13/cobra"

	accountrolesv2 "github.com/openshift/rosa/pkg/accountroles/v2"
	"github.com/openshift/rosa/pkg/interactive"
	"github.com/openshift/rosa/pkg/interactive/confirm"
	"github.com/openshift/rosa/pkg/rosa"
	"github.com/openshift/rosa/pkg/seaplane"
)

func runV2(cmd *cobra.Command, _ []string) {
	if err := validateV2Flags(cmd); err != nil {
		r := rosa.NewRuntime()
		r.Reporter.Errorf("%s", err)
		os.Exit(1)
	}
	r := rosa.NewRuntime().WithSeaplane()
	defer r.Cleanup()
	if err := createInstallerRoleV2(cmd, r); err != nil {
		r.Reporter.Errorf("Failed to prepare installer role: %v", seaplane.WithAPIErrorDetails(err))
		os.Exit(1)
	}
}

func validateV2Flags(cmd *cobra.Command) error {
	for _, flag := range []string{"external-id", "permissions-boundary", "version", "channel-group",
		"managed-policies", "mp", forcePolicyCreationFlag, "classic", "hosted-cp",
		route53RoleArnFlag, vpcEndpointRoleArnFlag} {
		if cmd.Flags().Changed(flag) {
			return fmt.Errorf("--%s is not supported for Platform API v2 installer-role setup", flag)
		}
	}
	mode, err := interactive.GetMode()
	if err != nil {
		return err
	}
	if mode != "" && mode != interactive.ModeAuto {
		return fmt.Errorf("installer-role setup for Platform API v2 supports only --mode auto")
	}
	return nil
}

func createInstallerRoleV2(cmd *cobra.Command, r *rosa.Runtime) error {
	path := args.path
	if path == "" {
		path = "/"
	}
	caller, err := arn.Parse(r.Creator.ARN)
	if err != nil {
		return fmt.Errorf("invalid verified caller ARN: %w", err)
	}
	client, err := accountrolesv2.NewClient(
		seaplane.ExplicitURL(), r.AWSConfig, r.Region, r.Creator.AccountID, r.Creator.ARN)
	if err != nil {
		return err
	}
	iamClient := iam.NewFromConfig(r.AWSConfig)
	ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Minute)
	defer cancel()
	plan, err := accountrolesv2.PrepareInstallerRole(ctx, client, iamClient, accountrolesv2.PrepareInstallerRoleRequest{
		Prefix: args.prefix, Path: path, AccountID: r.Creator.AccountID, Partition: caller.Partition,
	})
	if err != nil {
		return err
	}
	config := plan.Configuration
	r.Reporter.Infof("AWS account: %s", config.AccountID)
	r.Reporter.Infof("Installer role: %s (path %s)", config.RoleName, config.Path)
	if plan.Create {
		r.Reporter.Infof("Create installer role with trust policy: %s", plan.TrustPolicy)
	} else if plan.TrustChanged {
		r.Reporter.Infof("Merge installer trust policy: %s", plan.TrustPolicy)
	} else {
		r.Reporter.Infof("Installer trust already includes jump role %s", config.JumpRoleARN)
	}
	keys := make([]string, 0, len(config.RequiredTags))
	for key := range config.RequiredTags {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		r.Reporter.Infof("Shared tag: %s=%s", key, config.RequiredTags[key])
	}
	r.Reporter.Infof("Managed policy: %s", config.InstallerManagedPolicyARN)
	if !confirm.Confirm("prepare this installer role") {
		return nil
	}
	result, err := accountrolesv2.ApplyInstallerRole(ctx, client, iamClient, plan)
	if err != nil {
		return err
	}
	r.Reporter.Infof("Installer role '%s' is Ready (assignment %s).", config.InstallerRoleARN, result.AssignmentID)
	return nil
}
