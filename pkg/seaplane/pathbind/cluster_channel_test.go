// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package pathbind

import (
	"context"
	"testing"

	v1alpha1 "github.com/openshift-online/rosa-seaplane-api/api/v1alpha1/public"
	"github.com/spf13/cobra"
)

func TestClusterUpdateChannelPreservesHostedClusterChannel(t *testing.T) {
	cmd := &cobra.Command{}
	var input ClusterUpdateInput
	RegisterClusterUpdateFlags(cmd, &input)
	if err := cmd.ParseFlags([]string{"--channel", "stable-4.22"}); err != nil {
		t.Fatal(err)
	}
	normalizeClusterUpdateInput(cmd, &input)

	// The edit handler patches spec.channel separately until the SDK supports it.
	current := &v1alpha1.Cluster{}
	current.Spec.HostedCluster.Channel = "candidate"
	patch, err := buildClusterUpdateDocument(context.Background(), cmd, current, &input, &v1alpha1.Cluster{})
	if err != nil {
		t.Fatal(err)
	}
	if input.Channel != "stable-4.22" || len(patch) != 0 {
		t.Fatalf("unexpected channel %q and SDK patch %v", input.Channel, patch)
	}
}
