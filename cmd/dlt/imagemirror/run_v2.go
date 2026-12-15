// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package imagemirror

import (
	"context"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/openshift/rosa/pkg/interactive"
	"github.com/openshift/rosa/pkg/ocm"
	"github.com/openshift/rosa/pkg/rosa"
	"github.com/openshift/rosa/pkg/seaplane"
)

var (
	newSeaplaneRuntime = func() *rosa.Runtime { return rosa.NewRuntime().WithSeaplane() }
	exitFn             = os.Exit
)

func runV2(cmd *cobra.Command, argv []string, options *DeleteImageMirrorOptions) {
	r := newSeaplaneRuntime()
	defer r.Cleanup()
	if err := deleteImageMirrorV2(cmd, argv, r, options); err != nil {
		r.Reporter.Errorf("%s", err)
		exitFn(1)
	}
}

func deleteImageMirrorV2(
	cmd *cobra.Command, argv []string, r *rosa.Runtime, options *DeleteImageMirrorOptions,
) error {
	args := options.Args()
	if len(argv) == 1 && !cmd.Flag("id").Changed {
		args.Id = argv[0]
	}
	if args.Id == "" {
		return fmt.Errorf("image mirror ID is required. Specify it as an argument or use the --id flag")
	}

	clusterKey, err := ocm.GetClusterKey()
	if err != nil {
		return err
	}

	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	cluster, err := seaplane.ResolveReadyImageMirrorCluster(ctx, r.SeaplaneClient, clusterKey)
	if err != nil {
		return err
	}

	if !args.Yes {
		confirmed, err := interactive.GetBool(interactive.Input{
			Question: fmt.Sprintf("Are you sure you want to delete image mirror '%s' on cluster '%s'?",
				args.Id, clusterKey),
			Default:  false,
			Required: false,
		})
		if err != nil {
			return err
		}
		if !confirmed {
			return nil
		}
	}

	if err := seaplane.NewImageMirrorClient(r.SeaplaneClient).Delete(ctx, cluster.Name, args.Id); err != nil {
		return fmt.Errorf("failed to delete image mirror: %v", err)
	}
	r.Reporter.Infof("Image mirror '%s' has been deleted from cluster '%s'", args.Id, clusterKey)
	return nil
}
