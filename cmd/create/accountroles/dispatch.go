// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package accountroles

import (
	"github.com/spf13/cobra"

	"github.com/openshift/rosa/pkg/seaplane"
)

func dispatch(cmd *cobra.Command, argv []string) {
	if seaplane.Enabled() {
		runV2(cmd, argv)
		return
	}
	run(cmd, argv)
}
