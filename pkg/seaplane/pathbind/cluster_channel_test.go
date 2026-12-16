// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package pathbind

import (
	"context"
	"encoding/json"
	"testing"

	v1alpha1 "github.com/openshift-online/rosa-seaplane-api/api/v1alpha1/public"
	"github.com/openshift-online/rosa-seaplane-api/clientset/pathbind"
	"github.com/spf13/cobra"
)

func TestClusterUpdateChannelBindings(t *testing.T) {
	for _, tc := range []struct {
		flag, value               string
		wantChannel, wantSDKPatch string
	}{
		{"--channel", "stable-4.22", "stable-4.22", `{}`},
		{"--channel-group", "fast", "", `{"spec":{"hostedCluster":{"channel":"fast"}}}`},
	} {
		t.Run(tc.flag, func(t *testing.T) {
			cmd := &cobra.Command{}
			var input ClusterUpdateInput
			RegisterClusterUpdateFlags(cmd, &input)
			if err := cmd.ParseFlags([]string{tc.flag, tc.value}); err != nil {
				t.Fatal(err)
			}
			normalizeClusterUpdateInput(cmd, &input)

			// Until the SDK supports spec.channel, only the group goes through Expand.
			ctx := context.Background()
			obj := &v1alpha1.Cluster{}
			if err := pathbind.Expand(ctx, input, obj); err != nil {
				t.Fatal(err)
			}
			current := &v1alpha1.Cluster{}
			current.Spec.HostedCluster.Channel = "candidate"
			document, err := buildClusterUpdateDocument(ctx, cmd, current, &input, obj)
			if err != nil {
				t.Fatal(err)
			}
			patch, err := json.Marshal(document)
			if err != nil {
				t.Fatal(err)
			}
			if input.Channel != tc.wantChannel || string(patch) != tc.wantSDKPatch {
				t.Fatalf("got channel %q and SDK patch %s, want %q and %s",
					input.Channel, patch, tc.wantChannel, tc.wantSDKPatch)
			}
		})
	}
}
