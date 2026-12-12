// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package clusterautoscaler

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	errors "github.com/zgalor/weberr"

	"github.com/openshift/rosa/pkg/clusterautoscaler"
	"github.com/openshift/rosa/pkg/ocm"
)

// ValidateHostedCpAutoscalerFlags checks the flags passed to `rosa edit autoscaler` for a Hosted
// Control Plane cluster. It rejects the flags Phase-2 does not cover and requires at least one
// supported flag to be set; Clusters Service remains authoritative for every other rule (ranges,
// durations, duplicate expanders, the 4.20 version gate) and returns its own clear error for those.
func ValidateHostedCpAutoscalerFlags(cmd *cobra.Command) error {
	supported := SupportedHostedCpFlagNames()

	for _, flag := range clusterautoscaler.HostedCpUnsupportedFlagNames() {
		if cmd.Flags().Changed(flag) {
			return errors.UserErrorf(
				"Unable to use flag '--%s' when editing a Hosted Control Plane cluster autoscaler.\n"+
					"Supported flags are: '--%s'", flag, strings.Join(supported, "', '--"))
		}
	}

	for _, flag := range supported {
		if cmd.Flags().Changed(flag) {
			return nil
		}
	}

	return errors.UserErrorf(
		"Must supply at least one of the following flags: '--%s'. Editing a Hosted Control Plane "+
			"cluster autoscaler does not support interactive mode.", strings.Join(supported, "', '--"))
}

// ValidateHostedCpOnlyFlagsForClassic rejects the Phase-2 flags that exist only for Hosted Control
// Plane clusters (no Classic OCM equivalent) when used against a Classic cluster.
func ValidateHostedCpOnlyFlagsForClassic(cmd *cobra.Command) error {
	for _, flag := range hostedCpOnlyFlagNames() {
		if cmd.Flags().Changed(flag) {
			return errors.UserErrorf("Flag '--%s' is only supported for Hosted Control Plane clusters.", flag)
		}
	}
	return nil
}

// ValidateHostedCpPhase1FieldFormats applies the same client-side format and range checks that
// clusterautoscaler.GetAutoscalerOptions already applies to Classic edits, to the 3 Phase-1 fields that
// have one (max-node-provision-time, max-pod-grace-period, max-nodes-total; pod-priority-threshold has
// none beyond Cobra's own int parsing). These predate Phase-2 and must not be lost just because HCP
// edits no longer route through GetAutoscalerOptions: only the fields the user actually changed are
// checked, matching the sparse request this validates for. Clusters Service remains authoritative for
// everything these checks don't cover, such as the "15m-60m" and "greater than 600" semantic ranges.
func ValidateHostedCpPhase1FieldFormats(flags *pflag.FlagSet, args *clusterautoscaler.AutoscalerArgs) error {
	if flags.Changed(maxNodeProvisionTimeFlag) {
		if err := ocm.PositiveDurationStringValidator(args.MaxNodeProvisionTime); err != nil {
			return err
		}
	}
	if flags.Changed(maxPodGracePeriodFlag) {
		if err := ocm.NonNegativeInt32Validator(args.MaxPodGracePeriod); err != nil {
			return fmt.Errorf("error validating max-pod-grace-period: %s", err)
		}
	}
	if flags.Changed(maxNodesTotalFlag) {
		if err := ocm.NonNegativeInt32Validator(args.ResourceLimits.MaxNodesTotal); err != nil {
			return fmt.Errorf("error validating max-nodes-total: %s", err)
		}
	}
	return nil
}
