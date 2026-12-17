// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

// Package kubeconfig implements `rosa create kubeconfig`, which prints a
// kubeconfig for AWS IAM login to a hosted cluster. The kubeconfig runs
// `rosa create token` as its credential plugin.
package kubeconfig

import (
	"os"

	"github.com/spf13/cobra"

	"github.com/openshift/rosa/pkg/arguments"
	"github.com/openshift/rosa/pkg/reporter"
	"github.com/openshift/rosa/pkg/rosa"
	"github.com/openshift/rosa/pkg/seaplane"
)

var clusterName string

var Cmd = makeCmd()

func makeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "kubeconfig",
		Short: "Print a kubeconfig for AWS IAM login to a hosted cluster.",
		Long: "Print a kubeconfig that authenticates to a hosted cluster with your AWS IAM identity. " +
			"The kubeconfig calls the ROSA CLI as a credential plugin, so oc and kubectl obtain and " +
			"refresh short-lived tokens from your AWS credentials.",
		Example: `  # Write a kubeconfig for a cluster named "mycluster"
  rosa create kubeconfig --cluster=mycluster > kubeconfig`,
		Run:  run,
		Args: cobra.NoArgs,
	}
}

func init() {
	flags := Cmd.Flags()
	flags.StringVarP(&clusterName, "cluster", "c", "", "Name of the cluster.")
	_ = Cmd.MarkFlagRequired("cluster")
	arguments.AddRegionFlag(flags)
	arguments.AddProfileFlag(flags)
}

func run(cmd *cobra.Command, _ []string) {
	report := reporter.CreateReporter()
	if !seaplane.Enabled() {
		report.Errorf("rosa create kubeconfig requires a Platform API v2 endpoint")
		os.Exit(1)
	}
	r := rosa.NewRuntime().WithSeaplane()
	config, err := seaplane.ClusterKubeconfig(cmd.Context(), r.SeaplaneClient,
		clusterName, seaplane.ExplicitURL(), arguments.GetRegion(), arguments.GetProfile())
	if err != nil {
		report.Errorf("%s", err)
		os.Exit(1)
	}
	// Log in once now, so a missing grant or a cluster without AWS IAM login
	// fails here rather than on every kubectl command. The token is cached,
	// replacing any left from an earlier cluster of the same name, and serves
	// the first commands run with this kubeconfig.
	token, err := seaplane.RequestClusterToken(cmd.Context(), r.SeaplaneClient, clusterName)
	if err != nil {
		report.Errorf("%s", err)
		os.Exit(1)
	}
	cache := seaplane.NewDefaultTokenCache(seaplane.ExplicitURL(), r.Region, r.Creator.ARN, clusterName)
	if err := cache.Store(token); err != nil {
		report.Warnf("Could not cache the cluster token: %v", err)
	}
	if _, err := cmd.OutOrStdout().Write(config); err != nil {
		report.Errorf("%s", err)
		os.Exit(1)
	}
}
