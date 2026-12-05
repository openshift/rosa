// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package cluster

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/types"

	v1alpha1 "github.com/openshift-online/rosa-seaplane-api/api/v1alpha1/public"
	"github.com/openshift-online/rosa-seaplane-api/clientset/platform"
	"github.com/spf13/cobra"

	"github.com/openshift/rosa/pkg/aws"
	"github.com/openshift/rosa/pkg/clusterregistryconfig"
	"github.com/openshift/rosa/pkg/helper/roles"
	urlHelper "github.com/openshift/rosa/pkg/helper/url"
	rosainput "github.com/openshift/rosa/pkg/input"
	"github.com/openshift/rosa/pkg/ocm"
	"github.com/openshift/rosa/pkg/rosa"
	"github.com/openshift/rosa/pkg/seaplane"
	seaplanepathbind "github.com/openshift/rosa/pkg/seaplane/pathbind"
)

// seaplaneClusterUpdateInput is the backing store for seaplane-specific edit cluster flags.
var seaplaneClusterUpdateInput seaplanepathbind.ClusterUpdateInput

// supportedChannelGroups are channel-group values accepted by V2 edit.
// "nightly" is recognized but rejected without a V2 version catalog (parity with OCM).
var supportedChannelGroups = map[string]struct{}{
	"stable":    {},
	"candidate": {},
	"fast":      {},
	"eus":       {},
	"nightly":   {},
}

var (
	confirmRegistryChange = PromptUserToAcceptRegistryChange
	exitFn                = func(code int) { os.Exit(code) }
	seaplaneEditCluster   = func(cmd *cobra.Command) {
		r := rosa.NewRuntime().WithSeaplane()
		defer r.Cleanup()
		runSeaplaneEdit(r, cmd)
	}
)

// runSeaplaneEdit is a thin wrapper for direct test invocation.
func runSeaplaneEdit(r *rosa.Runtime, cmd *cobra.Command) {
	clusterKey, err := ocm.GetClusterKey()
	if err != nil || clusterKey == "" {
		r.Reporter.Errorf("--cluster is required")
		exitFn(1)
		return
	}

	clusterName, err := seaplane.ResolveClusterName(cmd.Context(), r.SeaplaneClient, clusterKey)
	if err != nil {
		r.Reporter.Errorf("%v", err)
		exitFn(1)
		return
	}

	h := &seaplaneClusterUpdate{
		clusterKey:  clusterKey,
		clusterName: clusterName,
		cmd:         cmd,
	}
	if err := h.PreRequest(cmd.Context(), r, &seaplaneClusterUpdateInput); err != nil {
		r.Reporter.Errorf("%v", err)
		exitFn(1)
		return
	}
	if h.registryConfig != nil && !confirmRegistryChange(r) {
		return
	}

	// Platform API update is a merge of only the fields present in the request
	// body. Sending a full Get→PUT round-trip fails validation because the public
	// projection includes service-set fields (issuerURL, empty release.image, …).
	// HostedCluster also lacks omitempty, so a typed Update always serializes an
	// empty nested object. Patch with an explicit partial spec avoids both issues.
	patch, err := h.buildSpecPatch(&seaplaneClusterUpdateInput)
	if err != nil {
		r.Reporter.Errorf("%v", err)
		exitFn(1)
		return
	}

	updated, err := r.SeaplaneClient.SeaplaneV1alpha1().Clusters().Patch(
		cmd.Context(), clusterName, types.MergePatchType, patch, platform.PatchOptions{})
	if err != nil {
		r.Reporter.Errorf("Failed to update cluster: %v", seaplane.WithAPIErrorDetails(err))
		exitFn(1)
		return
	}
	if err := h.PostResponse(cmd.Context(), r, updated); err != nil {
		r.Reporter.Errorf("%v", err)
		exitFn(1)
	}
}

// seaplaneClusterUpdate implements pre/post hooks for rosa edit cluster (Seaplane).
type seaplaneClusterUpdate struct {
	clusterKey            string
	clusterName           string
	cmd                   *cobra.Command
	additionalTrustBundle *string
	tags                  map[string]string
	registryConfig        *clusterregistryconfig.SeaplaneRegistryConfig
}

func (h *seaplaneClusterUpdate) PreRequest(ctx context.Context, r *rosa.Runtime,
	input *seaplanepathbind.ClusterUpdateInput) error {
	registry, registryErr := clusterregistryconfig.BuildSeaplaneRegistryConfig(clusterRegistryConfigArgs,
		clusterregistryconfig.SeaplaneRegistryConfigChanges{
			AllowedRegistries:          h.cmd.Flags().Changed("registry-config-allowed-registries"),
			BlockedRegistries:          h.cmd.Flags().Changed("registry-config-blocked-registries"),
			InsecureRegistries:         h.cmd.Flags().Changed("registry-config-insecure-registries"),
			AllowedRegistriesForImport: h.cmd.Flags().Changed("registry-config-allowed-registries-for-import"),
			AdditionalTrustedCA:        h.cmd.Flags().Changed("registry-config-additional-trusted-ca"),
			PlatformAllowlist:          h.cmd.Flags().Changed("registry-config-platform-allowlist"),
		})
	if registryErr != nil {
		return registryErr
	}
	h.registryConfig = registry
	tagsChanged := h.cmd.Flags().Changed("tags")
	if tagsChanged {
		tags, err := aws.ParseUserTags([]string{input.Tags}, aws.UserTagOptions{})
		if err != nil {
			return fmt.Errorf("invalid cluster AWS tags: %w", err)
		}
		h.tags = tags
	}

	channelChanged := h.cmd.Flags().Changed("channel-group") || h.cmd.Flags().Changed("channel")
	schedulerProfileChanged := h.cmd.Flags().Changed("scheduler-profile")
	additionalPrincipalsChanged := h.cmd.Flags().Changed("additional-allowed-principals")
	spotTerminationQueueChanged := h.cmd.Flags().Changed("spot-termination-queue-url")
	if !h.cmd.Flags().Changed("expiration") && !h.cmd.Flags().Changed("expiration-time") && !tagsChanged &&
		!h.cmd.Flags().Changed("delete-protection") &&
		!channelChanged && !schedulerProfileChanged && !h.cmd.Flags().Changed("no-proxy") &&
		!h.cmd.Flags().Changed("http-proxy") && !h.cmd.Flags().Changed("https-proxy") &&
		!h.cmd.Flags().Changed("additional-trust-bundle-file") &&
		!additionalPrincipalsChanged && !spotTerminationQueueChanged && h.registryConfig == nil {
		return fmt.Errorf(
			"specify at least one supported flag: --expiration, --expiration-time, " +
				"--tags, --delete-protection, --channel-group, --channel, --scheduler-profile, " +
				"--http-proxy, --https-proxy, --no-proxy, --additional-trust-bundle-file, " +
				"--additional-allowed-principals, --spot-termination-queue-url, --registry-config-*",
		)
	}

	// --expiration-time and --expiration are OCM-registered (hidden) flags that
	// registerIfNew skips. Bridge via validateExpiration() which reads args.*.
	// --delete-protection is an Seaplane-only flag registered by RegisterClusterUpdateFlags
	// and arrives directly from cobra — no bridge needed.
	// --channel-group / --channel are OCM-registered; bridged in buildSpecPatch via args.*.
	if h.cmd.Flags().Changed("expiration") || h.cmd.Flags().Changed("expiration-time") {
		expiry, err := validateExpiration()
		if err != nil {
			return err
		}
		if !expiry.IsZero() {
			input.ExpirationTimestamp = expiry.UTC().Format(time.RFC3339)
		}
	}

	if channelChanged {
		if err := validateSeaplaneChannelArgs(); err != nil {
			return err
		}
	}
	if additionalPrincipalsChanged {
		if _, err := additionalAllowedPrincipalsForSeaplaneEdit(); err != nil {
			return err
		}
	}
	if spotTerminationQueueChanged {
		queueURL := h.cmd.Flag("spot-termination-queue-url").Value.String()
		if queueURL != "" {
			if err := urlHelper.ValidateHTTPSQueueURL(queueURL); err != nil {
				return fmt.Errorf("invalid value for '--spot-termination-queue-url': %w", err)
			}
		}
		input.TerminationHandlerQueueURL = queueURL
	}
	if schedulerProfileChanged {
		switch input.SchedulerProfile {
		case seaplane.SchedulerProfileLowNodeUtilization,
			seaplane.SchedulerProfileHighNodeUtilization,
			seaplane.SchedulerProfileNoScoring:
		default:
			return fmt.Errorf(
				"unsupported scheduler profile %q; valid values are LowNodeUtilization, "+
					"HighNodeUtilization, and NoScoring", input.SchedulerProfile,
			)
		}
	}
	if h.cmd.Flags().Changed("http-proxy") {
		input.HttpProxy = args.httpProxy
		if input.HttpProxy == rosainput.DoubleQuotesToRemove {
			input.HttpProxy = ""
		}
		if err := ocm.ValidateHTTPProxy(input.HttpProxy); err != nil {
			return err
		}
	}
	if h.cmd.Flags().Changed("https-proxy") {
		input.HttpsProxy = args.httpsProxy
		if input.HttpsProxy == rosainput.DoubleQuotesToRemove {
			input.HttpsProxy = ""
		}
		if err := ocm.ValidateHTTPSProxy(input.HttpsProxy); err != nil {
			return err
		}
	}
	if h.cmd.Flags().Changed("no-proxy") {
		noProxy := strings.Join(args.noProxySlice, ",")
		if noProxy == rosainput.DoubleQuotesToRemove {
			noProxy = ""
		}
		if err := aws.UserNoProxyValidator(noProxy); err != nil {
			return err
		}
		if err := aws.UserNoProxyDuplicateValidator(noProxy); err != nil {
			return err
		}
		input.NoProxy = noProxy
	}
	if input.NoProxy != "" && h.cmd.Flags().Changed("no-proxy") &&
		h.cmd.Flags().Changed("http-proxy") && h.cmd.Flags().Changed("https-proxy") &&
		input.HttpProxy == "" && input.HttpsProxy == "" {
		return fmt.Errorf( //nolint:staticcheck // OCM parity
			"Failed to update cluster: no-proxy requires http-proxy or https-proxy")
	}
	if h.cmd.Flags().Changed("additional-trust-bundle-file") {
		bundleFile := args.additionalTrustBundleFile
		if bundleFile == rosainput.DoubleQuotesToRemove {
			bundleFile = ""
		}
		if err := ocm.ValidateAdditionalTrustBundle(bundleFile); err != nil {
			return err
		}
		bundle := ""
		if bundleFile != "" {
			data, err := os.ReadFile(bundleFile)
			if err != nil {
				return fmt.Errorf("failed to read additional trust bundle file: %w", err)
			}
			bundle = string(data)
		}
		h.additionalTrustBundle = &bundle
	}
	if input.NoProxy != "" && h.cmd.Flags().Changed("no-proxy") &&
		!h.cmd.Flags().Changed("http-proxy") && !h.cmd.Flags().Changed("https-proxy") {
		description, err := seaplane.GetClusterDescription(ctx, r.SeaplaneClient, h.clusterName)
		if err != nil {
			return fmt.Errorf("failed to retrieve cluster proxy settings: %w", seaplane.WithAPIErrorDetails(err))
		}
		proxy := description.Proxy
		hasProxy := proxy != nil && (proxy.HTTPProxy != "" || proxy.HTTPSProxy != "")
		if !hasProxy {
			return fmt.Errorf( //nolint:staticcheck // OCM parity
				"Expected at least one of the following: http-proxy, https-proxy")
		}
	}
	return nil
}

func validateSeaplaneChannelArgs() error {
	// Prefer --channel-group (OCM-style group name). --channel is the versioned
	// channel id (e.g. stable-4.20); accept any non-empty value for that flag.
	if args.channelGroup != "" {
		if _, ok := supportedChannelGroups[args.channelGroup]; !ok {
			// Capitalized to match OCM's user-facing error wording (e2e ContainSubstring).
			return fmt.Errorf("Unsupported channel group '%s'", args.channelGroup) //nolint:staticcheck // ST1005: OCM parity
		}
		// Without a V2 version catalog, nightly cannot be verified for the
		// cluster's current version — match OCM's "not available" wording.
		if args.channelGroup == "nightly" {
			return fmt.Errorf("is not available for the desired channel group")
		}
	}
	return nil
}

// buildSpecPatch returns a merge-patch body with only the fields the user changed.
func (h *seaplaneClusterUpdate) buildSpecPatch(input *seaplanepathbind.ClusterUpdateInput) ([]byte, error) {
	spec := map[string]any{}

	if h.cmd.Flags().Changed("expiration-time") || h.cmd.Flags().Changed("expiration") {
		if input.ExpirationTimestamp != "" {
			spec["expirationTimestamp"] = input.ExpirationTimestamp
		}
	}
	if h.cmd.Flags().Changed("delete-protection") {
		if input.DeleteProtection == nil {
			return nil, fmt.Errorf("delete-protection flag is set but value is missing")
		}
		spec["deleteProtection"] = *input.DeleteProtection
	}
	if h.cmd.Flags().Changed("tags") {
		spec["tags"] = h.tags
	}
	if h.cmd.Flags().Changed("channel-group") {
		// Keep OCM-style property for describe parity and set HostedCluster.Channel
		// (Platform API mutable field) from the same group name.
		spec["properties"] = map[string]any{"channel_group": args.channelGroup}
		spec["hostedCluster"] = map[string]any{"channel": args.channelGroup}
	}
	if h.cmd.Flags().Changed("channel") {
		hc, _ := spec["hostedCluster"].(map[string]any)
		if hc == nil {
			hc = map[string]any{}
		}
		hc["channel"] = args.channel
		spec["hostedCluster"] = hc
	}
	if h.cmd.Flags().Changed("additional-allowed-principals") {
		principals, err := additionalAllowedPrincipalsForSeaplaneEdit()
		if err != nil {
			return nil, err
		}
		hostedClusterAWSPatch(spec)["additionalAllowedPrincipals"] = principals
	}
	if h.cmd.Flags().Changed("spot-termination-queue-url") {
		hostedClusterAWSPatch(spec)["terminationHandlerQueueURL"] = input.TerminationHandlerQueueURL
	}
	configuration := map[string]any{}
	if h.registryConfig != nil {
		if image := h.registryConfig.ImagePatch(); len(image) > 0 {
			configuration["image"] = image
		}
		if h.registryConfig.AdditionalTrustedCA != nil {
			spec["registryAdditionalTrustedCA"] = h.registryConfig.AdditionalTrustedCA
		}
	}
	if h.cmd.Flags().Changed("scheduler-profile") {
		configuration["scheduler"] = map[string]any{"profile": input.SchedulerProfile}
	}
	proxy := map[string]any{}
	if h.cmd.Flags().Changed("http-proxy") {
		proxy["httpProxy"] = input.HttpProxy
	}
	if h.cmd.Flags().Changed("https-proxy") {
		proxy["httpsProxy"] = input.HttpsProxy
	}
	if h.cmd.Flags().Changed("no-proxy") {
		proxy["noProxy"] = input.NoProxy
	}
	if len(proxy) > 0 {
		configuration["proxy"] = proxy
	}
	if len(configuration) > 0 {
		hc, _ := spec["hostedCluster"].(map[string]any)
		if hc == nil {
			hc = map[string]any{}
		}
		hc["configuration"] = configuration
		spec["hostedCluster"] = hc
	}
	if h.cmd.Flags().Changed("additional-trust-bundle-file") {
		if h.additionalTrustBundle == nil {
			return nil, fmt.Errorf("additional trust bundle flag was set but value is missing")
		}
		spec["additionalTrustBundle"] = *h.additionalTrustBundle
	}

	if len(spec) == 0 {
		return nil, fmt.Errorf("no supported fields to update")
	}
	return json.Marshal(map[string]any{"spec": spec})
}

func hostedClusterPatch(spec map[string]any) map[string]any {
	hostedCluster, _ := spec["hostedCluster"].(map[string]any)
	if hostedCluster == nil {
		hostedCluster = map[string]any{}
		spec["hostedCluster"] = hostedCluster
	}
	return hostedCluster
}

func hostedClusterAWSPatch(spec map[string]any) map[string]any {
	hostedCluster := hostedClusterPatch(spec)
	platform, _ := hostedCluster["platform"].(map[string]any)
	if platform == nil {
		platform = map[string]any{}
		hostedCluster["platform"] = platform
	}
	awsPlatform, _ := platform["aws"].(map[string]any)
	if awsPlatform == nil {
		awsPlatform = map[string]any{}
		platform["aws"] = awsPlatform
	}
	return awsPlatform
}

func additionalAllowedPrincipalsForSeaplaneEdit() ([]string, error) {
	principals := args.additionalAllowedPrincipals
	if len(principals) == 1 &&
		(principals[0] == rosainput.DoubleQuotesToRemove || principals[0] == "") {
		return []string{}, nil
	}
	if len(principals) > 0 {
		if err := roles.ValidateAdditionalAllowedPrincipals(principals); err != nil {
			return nil, err
		}
	}
	return principals, nil
}

func (h *seaplaneClusterUpdate) PostResponse(_ context.Context, r *rosa.Runtime, _ *v1alpha1.Cluster) error {
	r.Reporter.Infof("Updated cluster '%s'", h.clusterKey)
	return nil
}
