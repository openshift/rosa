/*
Copyright (c) 2023 Red Hat, Inc.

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

package autoscaler

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/openshift/rosa/pkg/interactive/confirm"
	"github.com/openshift/rosa/pkg/ocm"
	"github.com/openshift/rosa/pkg/rosa"
)

const (
	use   = "autoscaler"
	short = "Delete autoscaler for cluster"
	long  = "Delete the autoscaler configuration for a cluster. On Classic clusters, this removes the " +
		"autoscaler. On Hosted Control Plane (HCP) clusters, every cluster always has an autoscaler, so " +
		"this resets it to its default values instead."
	example = `  # Delete the autoscaler config for a Classic cluster named "mycluster"
  rosa delete autoscaler --cluster=mycluster

  # Reset the autoscaler to its default values for a Hosted Control Plane cluster named "myhcpcluster"
  rosa delete autoscaler --cluster=myhcpcluster`
)

var aliases = []string{"cluster-autoscaler"}

func NewDeleteAutoscalerCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     use,
		Aliases: aliases,
		Short:   short,
		Long:    long,
		Example: example,
		Args:    cobra.NoArgs,
		Run:     rosa.DefaultRunner(rosa.RuntimeWithOCM(), DeleteAutoscalerRunner()),
	}

	flags := cmd.Flags()
	ocm.AddClusterFlag(cmd)
	confirm.AddFlag(flags)
	return cmd
}

func DeleteAutoscalerRunner() rosa.CommandRunner {
	return func(ctx context.Context, r *rosa.Runtime, _ *cobra.Command, _ []string) error {
		clusterKey := r.GetClusterKey()
		cluster, err := r.OCMClient.GetCluster(clusterKey, r.Creator)
		if err != nil {
			return err
		}

		isHostedCp := cluster.Hypershift().Enabled()

		confirmPrompt := "delete cluster autoscaler"
		if isHostedCp {
			confirmPrompt = "reset the cluster autoscaler to its default values"
		}
		if !confirm.Confirm("%s", confirmPrompt) {
			return nil
		}

		r.Reporter.Debugf("Deleting autoscaler for cluster '%s'", clusterKey)

		err = r.OCMClient.DeleteClusterAutoscaler(cluster.ID())
		if err != nil {
			return fmt.Errorf("failed to delete autoscaler configuration for cluster '%s': %s",
				cluster.ID(), err)
		}

		if isHostedCp {
			r.Reporter.Infof("Successfully reset autoscaler configuration for cluster '%s' to default values",
				cluster.ID())
		} else {
			r.Reporter.Infof("Successfully deleted autoscaler configuration for cluster '%s'", cluster.ID())
		}
		return nil
	}
}
