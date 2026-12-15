// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package imagemirrors

import (
	"github.com/spf13/cobra"

	"github.com/openshift/rosa/pkg/rosa"
	"github.com/openshift/rosa/pkg/seaplane"
)

var (
	seaplaneEnabled = seaplane.Enabled
	runPlatformAPI  = runV2
	runOCM          = func(options *ListImageMirrorsOptions) func(*cobra.Command, []string) {
		return rosa.DefaultRunner(rosa.RuntimeWithOCM(), ListImageMirrorsRunner(options))
	}
)

func dispatch(options *ListImageMirrorsOptions) func(*cobra.Command, []string) {
	return func(cmd *cobra.Command, argv []string) {
		if seaplaneEnabled() {
			runPlatformAPI(cmd, argv, options)
			return
		}
		runOCM(options)(cmd, argv)
	}
}
