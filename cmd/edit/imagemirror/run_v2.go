// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package imagemirror

import (
	"context"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/openshift/rosa/pkg/ocm"
	"github.com/openshift/rosa/pkg/rosa"
	"github.com/openshift/rosa/pkg/seaplane"
)

var (
	newSeaplaneRuntime = func() *rosa.Runtime { return rosa.NewRuntime().WithSeaplane() }
	exitFn             = os.Exit
)

func runV2(cmd *cobra.Command, argv []string, options *EditImageMirrorOptions) {
	r := newSeaplaneRuntime()
	defer r.Cleanup()
	if err := editImageMirrorV2(cmd, argv, r, options); err != nil {
		r.Reporter.Errorf("%s", err)
		exitFn(1)
	}
}

func editImageMirrorV2(
	cmd *cobra.Command, argv []string, r *rosa.Runtime, options *EditImageMirrorOptions,
) error {
	args := options.Args()
	if len(argv) == 1 && !cmd.Flag("id").Changed {
		args.Id = argv[0]
	}
	if args.Id == "" {
		return fmt.Errorf("image mirror ID is required. Specify it as an argument or use the --id flag")
	}
	if len(args.Mirrors) == 0 {
		return fmt.Errorf("at least one mirror registry must be specified")
	}
	if err := seaplane.ValidateImageMirrorType(args.Type); err != nil {
		return err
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

	updated, err := seaplane.NewImageMirrorClient(r.SeaplaneClient).Update(
		ctx, cluster.Name, args.Id, args.Mirrors,
	)
	if err != nil {
		return fmt.Errorf("failed to edit image mirror: %v", err)
	}
	r.Reporter.Infof("Image mirror '%s' has been updated on cluster '%s'", updated.ID, clusterKey)
	r.Reporter.Infof("Source: %s", updated.Source)
	r.Reporter.Infof("Updated mirrors: %v", updated.Mirrors)
	return nil
}
