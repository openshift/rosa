// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package imagemirrors

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/openshift/rosa/pkg/ocm"
	"github.com/openshift/rosa/pkg/output"
	"github.com/openshift/rosa/pkg/rosa"
	"github.com/openshift/rosa/pkg/seaplane"
)

func runV2(cmd *cobra.Command, _ []string, _ *ListImageMirrorsOptions) {
	r := rosa.NewRuntime().WithSeaplane()
	defer r.Cleanup()
	if err := listImageMirrorsV2(cmd, r, os.Stdout); err != nil {
		r.Reporter.Errorf("%s", err)
		os.Exit(1)
	}
}

func listImageMirrorsV2(cmd *cobra.Command, r *rosa.Runtime, writer io.Writer) error {
	clusterKey, err := ocm.GetClusterKey()
	if err != nil {
		return err
	}

	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	cluster, err := seaplane.ResolveCluster(ctx, r.SeaplaneClient, clusterKey)
	if err != nil {
		return err
	}

	imageMirrors, err := seaplane.NewImageMirrorClient(r.SeaplaneClient).List(ctx, cluster.Name)
	if err != nil {
		return fmt.Errorf("failed to list image mirrors: %v", err)
	}
	if output.HasFlag() {
		return output.Print(imageMirrors)
	}
	if len(imageMirrors) == 0 {
		r.Reporter.Infof("No image mirrors found for cluster '%s'", clusterKey)
		return nil
	}

	table := tabwriter.NewWriter(writer, 0, 0, 2, ' ', 0)
	fmt.Fprintf(table, "ID\tTYPE\tSOURCE\tMIRRORS\n")
	for _, mirror := range imageMirrors {
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\n",
			mirror.ID,
			mirror.Type,
			mirror.Source,
			strings.Join(mirror.Mirrors, ", "),
		)
	}
	table.Flush()
	return nil
}
