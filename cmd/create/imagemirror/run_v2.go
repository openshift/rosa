// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package imagemirror

import (
	"context"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/openshift/rosa/pkg/helper"
	"github.com/openshift/rosa/pkg/ocm"
	"github.com/openshift/rosa/pkg/rosa"
	"github.com/openshift/rosa/pkg/seaplane"
)

var (
	newSeaplaneRuntime = func() *rosa.Runtime { return rosa.NewRuntime().WithSeaplane() }
	exitFn             = os.Exit
)

func runV2(cmd *cobra.Command, _ []string, options *CreateImageMirrorOptions) {
	r := newSeaplaneRuntime()
	defer r.Cleanup()
	if err := createImageMirrorV2(cmd, r, options); err != nil {
		r.Reporter.Errorf("%s", err)
		exitFn(1)
	}
}

func createImageMirrorV2(
	cmd *cobra.Command, r *rosa.Runtime, options *CreateImageMirrorOptions,
) error {
	args := options.Args()
	clusterKey, err := ocm.GetClusterKey()
	if err != nil {
		return err
	}
	if len(args.Mirrors) == 0 {
		return fmt.Errorf("at least one mirror registry must be specified")
	}
	if err := seaplane.ValidateImageMirrorType(args.Type); err != nil {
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

	mirrorType := args.Type
	if mirrorType == "" {
		mirrorType = seaplane.ImageMirrorTypeDigest
	}
	mirrorID := args.Id
	if mirrorID == "" {
		mirrorID = fmt.Sprintf("image-mirror-%s", helper.RandomLabel(8))
	}

	created, err := seaplane.NewImageMirrorClient(r.SeaplaneClient).Create(ctx, cluster.Name, seaplane.ImageMirror{
		ID:      mirrorID,
		Type:    mirrorType,
		Source:  args.Source,
		Mirrors: args.Mirrors,
	})
	if err != nil {
		return fmt.Errorf("failed to create image mirror: %v", err)
	}
	r.Reporter.Infof("Image mirror with ID '%s' has been created on cluster '%s'",
		created.ID, clusterKey)
	r.Reporter.Infof("Source: %s", created.Source)
	r.Reporter.Infof("Mirrors: %v", created.Mirrors)
	return nil
}
