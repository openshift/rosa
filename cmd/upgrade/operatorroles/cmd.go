/*
Copyright (c) 2021 Red Hat, Inc.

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

package operatorroles

import (
	"fmt"
	"os"
	"strings"

	cmv1 "github.com/openshift-online/ocm-sdk-go/clustersmgmt/v1"
	"github.com/spf13/cobra"

	"github.com/openshift/rosa/pkg/aws"
	awscb "github.com/openshift/rosa/pkg/aws/commandbuilder"
	"github.com/openshift/rosa/pkg/helper/roles"
	"github.com/openshift/rosa/pkg/interactive"
	"github.com/openshift/rosa/pkg/interactive/confirm"
	"github.com/openshift/rosa/pkg/ocm"
	"github.com/openshift/rosa/pkg/rosa"
)

var args struct {
	upgradeVersion string
}

var Cmd = &cobra.Command{
	Use:     "operator-roles",
	Aliases: []string{"operator-role", "operatorroles"},
	Short:   "Upgrade operator IAM roles for a cluster.",
	Long:    "Upgrade cluster-specific operator IAM roles to latest version.",
	Example: `  # Upgrade cluster-specific operator IAM roles
  rosa upgrade operators-roles`,
	Args: cobra.NoArgs,
	Run:  run,
}

func init() {
	flags := Cmd.Flags()

	interactive.AddModeFlag(Cmd)
	ocm.AddClusterFlag(Cmd)

	flags.StringVar(
		&args.upgradeVersion,
		"version",
		"",
		"Version of OpenShift that the cluster will be upgraded to",
	)

	confirm.AddFlag(flags)
	interactive.AddFlag(flags)
}

func run(cmd *cobra.Command, _ []string) {
	r := rosa.NewRuntime().WithAWS().WithOCM()
	defer r.Cleanup()
	err := runWithRuntime(r, cmd)
	if err != nil {
		_ = r.Reporter.Errorf("%s", err)
		os.Exit(1)
	}
}

// runWithRuntime upgrades operator roles using versions compatible with the cluster topology.
func runWithRuntime(r *rosa.Runtime, cmd *cobra.Command) error {
	mode, err := interactive.GetMode()
	if err != nil {
		return fmt.Errorf("%s", err)
	}

	clusterKey := r.GetClusterKey()
	cluster := r.FetchCluster()

	product := ""
	if cluster.Hypershift().Enabled() {
		product = ocm.HcpProduct
	}

	/**
	we dont want to give this option to the end-user. Adding this as a support for srep if needed.
	*/
	if args.upgradeVersion != "" {
		version := args.upgradeVersion
		availableUpgrades := ocm.GetAvailableUpgradesByCluster(cluster)
		if len(availableUpgrades) == 0 {
			r.Reporter.Warnf("There are no available upgrades")
			return nil
		}
		// Check that the version is valid
		validVersion := false
		for _, v := range availableUpgrades {
			if v == version {
				validVersion = true
				break
			}
		}
		if !validVersion {
			return fmt.Errorf("expected a valid version to upgrade the cluster")
		}
	}

	// Without an upgrade target the policy version is the latest version of the cluster's
	// channel group, resolved up front for every path as it always has been.
	policyVersion := ""
	if args.upgradeVersion == "" {
		policyVersion, err = r.OCMClient.GetLatestVersionWithProduct(product, cluster.Version().ChannelGroup())
		if err != nil {
			return fmt.Errorf("error getting latest version: %s", err)
		}
	}

	operatorRoles, hasOperatorRoles := cluster.AWS().STS().GetOperatorIAMRoles()
	if !hasOperatorRoles || len(operatorRoles) == 0 {
		return fmt.Errorf("cluster '%s' doesn't have any operator roles associated with it",
			clusterKey)
	}

	prefix, err := aws.GetPrefixFromInstallerAccountRole(cluster)
	if err != nil {
		return fmt.Errorf("error getting account role prefix for the cluster '%s': %v",
			clusterKey, err)
	}
	unifiedPath, err := aws.GetPathFromAccountRole(cluster, aws.AccountRoles[aws.InstallerAccountRole].Name)
	if err != nil {
		return fmt.Errorf("expected a valid path for '%s': %v", cluster.AWS().STS().RoleARN(), err)
	}

	env, err := ocm.GetEnv()
	if err != nil {
		return fmt.Errorf("failed to determine OCM environment: %v", err)
	}

	managedPolicies := cluster.AWS().STS().ManagedPolicies()

	credRequests, err := r.OCMClient.GetCredRequests(cluster.Hypershift().Enabled())
	if err != nil {
		return fmt.Errorf("error getting operator credential request from OCM %s", err)
	}

	policies, err := r.OCMClient.GetPolicies("OperatorRole")
	if err != nil {
		return fmt.Errorf("error fetching operator role policies: %s", err)
	}

	if managedPolicies {
		mode, err = handleModeFlag(cmd, mode)
		if err != nil {
			return fmt.Errorf("%s", err)
		}

		hostedCPPolicies := aws.IsHostedCPManagedPolicies(cluster)

		err = roles.ValidateOperatorRolesManagedPolicies(r, cluster, credRequests, policies, mode, prefix, unifiedPath,
			args.upgradeVersion, hostedCPPolicies)
		if err != nil {
			return fmt.Errorf("failed while validating managed policies: %v", err)
		}

		r.Reporter.Infof("Cluster '%s' operator roles have attached managed policies. "+
			"An upgrade isn't needed", cluster.Name())
		return nil
	}

	// An upgrade target was supplied and validated above, so the policy version follows it
	// and the checks below agree with 'rosa upgrade roles --cluster-version'. It is resolved
	// here, past the managed policies branch, which never compares policy versions.
	if args.upgradeVersion != "" {
		policyVersion, err = policyVersionForUpgradeTarget(r.OCMClient, args.upgradeVersion, product,
			cluster.Version().ChannelGroup())
		if err != nil {
			return err
		}
	}

	isAccountRoleUpgradeNeed := false
	// If this is invoked from upgrade cluster then we already performed upgrade account roles

	//Check if account roles are up-to-date
	isAccountRoleUpgradeNeed, err = r.AWSClient.IsUpgradedNeededForAccountRolePolicies(
		prefix, policyVersion)
	if err != nil {
		return fmt.Errorf("%s", err)
	}
	if isAccountRoleUpgradeNeed {
		return fmt.Errorf("account roles with prefix '%s' need to be upgraded before operator roles, "+
			"roles can be upgraded with the following command:"+
			" rosa upgrade account-roles --prefix %s", prefix, prefix)
	}

	isOperatorPolicyUpgradeNeeded, err := r.AWSClient.IsUpgradedNeededForOperatorRolePoliciesUsingPrefix(prefix,
		r.Creator.Partition, r.Creator.AccountID, policyVersion, credRequests, unifiedPath)
	if err != nil {
		return fmt.Errorf("%s", err)
	}

	version := args.upgradeVersion
	if version == "" {
		version = cluster.Version().RawID()
	}

	//Check if the upgrade is needed for the operators
	missingRolesInCS, err := r.OCMClient.FindMissingOperatorRolesForUpgrade(cluster, version, credRequests)
	if err != nil {
		return fmt.Errorf("error finding operator roles for upgrade '%s'", err)
	}

	if len(missingRolesInCS) <= 0 && !isOperatorPolicyUpgradeNeeded {
		r.Reporter.Infof("Operator roles associated with the cluster '%s' are already up-to-date.", cluster.ID())
		return nil
	}

	if len(missingRolesInCS) > 0 || isOperatorPolicyUpgradeNeeded {
		r.Reporter.Infof("Starting to upgrade the operator IAM roles and policies")
	}

	mode, err = handleModeFlag(cmd, mode)
	if err != nil {
		return fmt.Errorf("%s", err)
	}

	if isOperatorPolicyUpgradeNeeded {
		err = upgradeOperatorPolicies(mode, r, prefix, isAccountRoleUpgradeNeed,
			policies, env, policyVersion, credRequests, cluster, unifiedPath)
		if err != nil {
			return fmt.Errorf("%s", err)
		}
	}

	if len(missingRolesInCS) > 0 {
		err = roles.CreateMissingRoles(r, missingRolesInCS, cluster, mode, prefix, policies, unifiedPath, false)
		if err != nil {
			return fmt.Errorf("error creating operator roles: %s", err)
		}
	}
	return nil
}

// policyVersionForUpgradeTarget returns the major.minor IAM policy version the account and
// operator role policies are compared against, and tagged with when they are upgraded.
//
// upgradeVersion is the cluster upgrade target from '--version', which the caller must
// already have validated against the cluster's available upgrades. A cluster advertises its
// available upgrades independently of the policy version catalog, so a target can still be
// missing from the catalog, which this reports as such.
func policyVersionForUpgradeTarget(ocmClient *ocm.Client, upgradeVersion, product,
	channelGroup string) (string, error) {
	targetPolicyVersion, err := ocm.ParseVersion(upgradeVersion)
	if err != nil {
		return "", fmt.Errorf("error parsing cluster upgrade version '%s': %s", upgradeVersion, err)
	}

	policyVersion, err := ocmClient.GetPolicyVersionWithProduct(product, targetPolicyVersion, channelGroup)
	if err != nil {
		return "", fmt.Errorf("error getting policy version '%s' for cluster upgrade version '%s': %s",
			targetPolicyVersion, upgradeVersion, err)
	}
	return policyVersion, nil
}

func upgradeOperatorPolicies(mode string, r *rosa.Runtime,
	prefix string, isAccountRoleUpgradeNeed bool, policies map[string]*cmv1.AWSSTSPolicy, env string,
	defaultPolicyVersion string, credRequests map[string]*cmv1.STSOperator, cluster *cmv1.Cluster,
	policyPath string) error {
	switch mode {
	case interactive.ModeAuto:
		if !confirm.Prompt(true, "Upgrade the operator role policy to version %s?", defaultPolicyVersion) {
			return nil
		}
		err := aws.UpgradeOperatorRolePolicies(r.Reporter, r.AWSClient, r.Creator.Partition,
			r.Creator.AccountID, prefix, policies, defaultPolicyVersion, credRequests, policyPath, cluster)
		if err != nil {
			if strings.Contains(err.Error(), "Throttling") {
				r.OCMClient.LogEvent("ROSAUpgradeOperatorRolesModeAuto", map[string]string{
					ocm.Response:   ocm.Failure,
					ocm.Version:    defaultPolicyVersion,
					ocm.IsThrottle: "true",
				})
			}
			return r.Reporter.Errorf("Error upgrading the operator policies: %s", err)
		}
		return nil
	case interactive.ModeManual:
		err := aws.GenerateOperatorRolePolicyFiles(r.Reporter, policies, credRequests,
			cluster.AWS().PrivateHostedZoneRoleARN(), r.Creator.Partition)
		if err != nil {
			r.Reporter.Errorf("There was an error generating the policy files: %s", err)
			os.Exit(1)
		}

		if r.Reporter.IsTerminal() {
			r.Reporter.Infof("All policy files saved to the current directory")
			r.Reporter.Infof("Run the following commands to upgrade the operator IAM policies:\n")
			if isAccountRoleUpgradeNeed {
				r.Reporter.Warnf("Operator role policies MUST only be upgraded after " +
					"Account Role policies upgrade has completed.\n")
			}
		}
		commands := aws.BuildOperatorRoleCommands(prefix, r.Creator.Partition, r.Creator.AccountID, r.AWSClient,
			defaultPolicyVersion, credRequests, policyPath, cluster)
		fmt.Println(awscb.JoinCommands(commands))
	default:
		return r.Reporter.Errorf("Invalid mode. Allowed values are %s", interactive.Modes)
	}
	return nil
}

func handleModeFlag(cmd *cobra.Command, mode string) (string, error) {
	// Determine if interactive mode is needed
	if !interactive.Enabled() && !cmd.Flags().Changed("mode") {
		interactive.Enable()
	}

	if interactive.Enabled() {
		var err error
		mode, err = interactive.GetOptionMode(cmd, mode, "Operator IAM role/policy upgrade mode")
		if err != nil {
			return "", fmt.Errorf("expected a valid operator IAM role upgrade mode: %s", err)
		}
	}
	return mode, nil
}
