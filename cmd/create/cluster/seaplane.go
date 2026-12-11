// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package cluster

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	ec2svc "github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	v1alpha1 "github.com/openshift-online/rosa-seaplane-api/api/v1alpha1/public"
	hypershiftv1beta1 "github.com/openshift/hypershift/api/hypershift/v1beta1"
	"github.com/spf13/cobra"

	rosaaws "github.com/openshift/rosa/pkg/aws"
	"github.com/openshift/rosa/pkg/clusterautoscaler"
	"github.com/openshift/rosa/pkg/clusterregistryconfig"
	"github.com/openshift/rosa/pkg/helper/roles"
	urlHelper "github.com/openshift/rosa/pkg/helper/url"
	"github.com/openshift/rosa/pkg/interactive"
	"github.com/openshift/rosa/pkg/ocm"
	"github.com/openshift/rosa/pkg/rosa"
	"github.com/openshift/rosa/pkg/seaplane"
	seaplanepathbind "github.com/openshift/rosa/pkg/seaplane/pathbind"
)

// maxSeaplaneClusterTags is the number of customer AWS tags the Platform API
// accepts on spec.tags. HyperShift caps platform.aws.resourceTags at 25 entries
// and the operator injects 2 system tags (red-hat-managed and
// kubernetes.io/cluster/<id>), leaving 23 for the customer.
const maxSeaplaneClusterTags = 23

// seaplaneClusterInput is the backing store for all seaplane-specific create cluster flags.
// RegisterClusterCreateFlags binds cobra flags to its fields; runSeaplane reads from it.
var seaplaneClusterInput seaplanepathbind.ClusterCreateInput

// seaplaneExitFn, seaplaneDescribeSubnets, and seaplaneCreateCluster are package-level
// vars so tests can stub the seaplane path without real AWS calls.
var (
	seaplaneExitFn = func(code int) { os.Exit(code) }

	seaplaneDescribeSubnets = func(
		ctx context.Context, cfg awssdk.Config, subnetID string,
	) (*ec2svc.DescribeSubnetsOutput, error) {
		return ec2svc.NewFromConfig(cfg).DescribeSubnets(ctx, &ec2svc.DescribeSubnetsInput{
			SubnetIds: []string{subnetID},
		})
	}

	seaplaneCreateCluster = func(cmd *cobra.Command) {
		r := rosa.NewRuntime().WithSeaplane()
		defer r.Cleanup()
		// Seaplane create bypasses the classic hosted-cp validation in run(); reject classic-only flags here.
		if err := rejectUnsupportedSeaplaneCreateFlags(cmd); err != nil {
			r.Reporter.Errorf("%v", err)
			seaplaneExitFn(1)
			return
		}
		if err := runSeaplaneCreate(context.Background(), r, cmd); err != nil {
			r.Reporter.Errorf("Failed to create cluster: %v", seaplane.WithAPIErrorDetails(err))
			seaplaneExitFn(1)
		}
	}
)

// rejectUnsupportedSeaplaneCreateFlags rejects flags that select classic-only
// behavior and must not reach Platform API create.
func rejectUnsupportedSeaplaneCreateFlags(cmd *cobra.Command) error {
	if cmd == nil {
		return nil
	}

	unsupportedFlags := classicOnlyFlagsChanged(cmd)
	if len(unsupportedFlags) == 0 {
		return nil
	}
	return fmt.Errorf("the following flags are not supported for Seaplane cluster creation: %s",
		strings.Join(unsupportedFlags, ", "))
}

// runSeaplane is a thin wrapper for direct test invocation without a real cobra.Command.
func runSeaplane(r *rosa.Runtime) {
	if err := runSeaplaneCreate(context.Background(), r, nil); err != nil {
		seaplaneExitFn(1)
	}
}

func runSeaplaneCreate(ctx context.Context, r *rosa.Runtime, cmd *cobra.Command) error {
	input := newSeaplaneClusterCreateInput()
	runtime := *r
	fields := seaplane.ClusterCreateFields{Channel: input.Channel, TrustBundleFile: args.additionalTrustBundleFile}
	if args.httpProxy != "" || args.httpsProxy != "" || len(args.noProxySlice) > 0 {
		fields.Proxy = &seaplane.ClusterProxy{
			HTTPProxy: args.httpProxy, HTTPSProxy: args.httpsProxy, NoProxy: strings.Join(args.noProxySlice, ","),
		}
	}
	runtime.SeaplaneClient = seaplane.WithClusterCreateFields(r.SeaplaneClient, fields)

	handler := &seaplaneClusterCreate{cmd: cmd, describeSubnets: seaplaneDescribeSubnets}
	if args.dryRun {
		if err := handler.PreRequest(ctx, &runtime, input); err != nil {
			return err
		}
		r.Reporter.Infof("Cluster %q passed Seaplane preflight checks; no Platform API create request was sent.",
			input.Name)
		return nil
	}
	return seaplanepathbind.RunCreateCluster(ctx, &runtime, cmd, input, handler)
}

// Shared flags are bound to args by OCM. Copy them before prompting so the
// generated workflow sees supplied values and keeps any interactive answers.
func newSeaplaneClusterCreateInput() *seaplanepathbind.ClusterCreateInput {
	input := seaplaneClusterInput
	input.Name = args.clusterName
	input.OperatorRolesPrefix = args.operatorRolesPrefix
	input.Channel = strings.TrimSpace(args.channel)
	input.Version = strings.TrimSpace(args.version)
	if input.SubnetID == "" && len(args.subnetIDs) > 0 {
		input.SubnetID = args.subnetIDs[0]
	}
	return &input
}

// seaplaneClusterCreate implements seaplanepathbind.ClusterCreateHandler for rosa create cluster.
type seaplaneClusterCreate struct {
	seaplanepathbind.GeneratedClusterCreatePrompt
	cmd             *cobra.Command
	describeSubnets func(context.Context, awssdk.Config, string) (*ec2svc.DescribeSubnetsOutput, error)
}

func (h *seaplaneClusterCreate) Prompt(ctx context.Context, r *rosa.Runtime, cmd *cobra.Command,
	input *seaplanepathbind.ClusterCreateInput) error {
	if err := h.GeneratedClusterCreatePrompt.Prompt(ctx, r, cmd, input); err != nil {
		return err
	}
	if input.Channel != "" || input.Version != "" {
		return nil
	}

	var err error
	input.Version, err = interactive.GetString(interactive.Input{
		Question: "OpenShift release image for the cluster.",
		Help:     "Enter a full OCP release image pullspec. To let the Platform API choose an image, use --channel.",
		Required: true,
	})
	input.Version = strings.TrimSpace(input.Version)
	return err
}

func (h *seaplaneClusterCreate) PreRequest(
	ctx context.Context,
	r *rosa.Runtime,
	input *seaplanepathbind.ClusterCreateInput,
) error {
	if h.cmd != nil {
		registry, err := clusterregistryconfig.BuildSeaplaneRegistryConfig(clusterRegistryConfigArgs,
			clusterregistryconfig.SeaplaneRegistryConfigChanges{
				AllowedRegistries:          h.cmd.Flags().Changed("registry-config-allowed-registries"),
				BlockedRegistries:          h.cmd.Flags().Changed("registry-config-blocked-registries"),
				InsecureRegistries:         h.cmd.Flags().Changed("registry-config-insecure-registries"),
				AllowedRegistriesForImport: h.cmd.Flags().Changed("registry-config-allowed-registries-for-import"),
				AdditionalTrustedCA:        h.cmd.Flags().Changed("registry-config-additional-trusted-ca"),
				PlatformAllowlist:          h.cmd.Flags().Changed("registry-config-platform-allowlist"),
			})
		if err != nil {
			return err
		}
		if registry != nil {
			input.AllowedRegistries = string(registry.AllowedRegistries)
			input.BlockedRegistries = string(registry.BlockedRegistries)
			input.InsecureRegistries = string(registry.InsecureRegistries)
			input.AllowedRegistriesForImport = string(registry.AllowedRegistriesForImport)
			input.RegistryAdditionalTrustedCA = string(registry.AdditionalTrustedCA)
		}
	}
	if err := validateSeaplaneNetwork(
		args.machineCIDR,
		args.serviceCIDR,
		args.podCIDR,
		args.multiAZ,
		args.hostPrefix,
	); err != nil {
		return err
	}

	if args.spotTerminationQueueUrl != "" {
		if err := urlHelper.ValidateHTTPSQueueURL(args.spotTerminationQueueUrl); err != nil {
			return fmt.Errorf("invalid value for '--spot-termination-queue-url': %w", err)
		}
		input.TerminationHandlerQueueURL = args.spotTerminationQueueUrl
	}

	// --expiration-time / --expiration are OCM-registered (hidden) flags; bridge via
	// validateExpiration() which reads args.*. Safe to call unconditionally — it
	// returns a zero time when neither flag was passed so nothing changes.
	expiry, err := validateExpiration()
	if err != nil {
		return err
	}
	if !expiry.IsZero() {
		input.ExpirationTimestamp = expiry.UTC().Format(time.RFC3339)
	}

	// input.DeleteProtection arrives directly from cobra via the Platform API flag
	// --delete-protection — no bridge needed.

	if input.Name == "" {
		return fmt.Errorf("--cluster-name is required")
	}
	if input.OperatorRolesPrefix == "" {
		return fmt.Errorf("--operator-roles-prefix is required")
	}
	if input.SubnetID == "" {
		return fmt.Errorf("--subnet-id (or --subnet-ids) is required")
	}
	switch {
	case input.Channel == "" && input.Version == "":
		return fmt.Errorf("specify --channel or a full OCP release image with --version")
	case input.Channel != "" && input.Version != "":
		return fmt.Errorf("--channel and --version are mutually exclusive for Seaplane cluster creation")
	}
	if err := validateSeaplaneNetworkType(args.networkType); err != nil {
		return err
	}
	if args.noCni && args.networkType != "" {
		return fmt.Errorf("--no-cni and --network-type are mutually exclusive parameters")
	}
	if err := validateSeaplaneClusterProxyFlags(); err != nil {
		return err
	}
	if err := setAdditionalAllowedPrincipals(input); err != nil {
		return err
	}
	input.Disabled, err = encodeSeaplaneClusterCapabilities("disable-cluster-capabilities", input.Disabled)
	if err != nil {
		return err
	}
	input.Enabled, err = encodeSeaplaneClusterCapabilities("enable-cluster-capabilities", input.Enabled)
	if err != nil {
		return err
	}

	// OIDC config ID is optional but recommended
	if args.oidcConfigId == "" {
		r.Reporter.Warnf("--oidc-config-id not provided, cluster will use auto-generated OIDC config")
	} else {
		oidcConfig, err := seaplane.ResolveOidcConfig(ctx, r.SeaplaneClient, args.oidcConfigId)
		if err != nil {
			return fmt.Errorf("failed to resolve OIDC config %q: %w", args.oidcConfigId, err)
		}
		input.OidcConfigId = string(oidcConfig.UID)
		r.Reporter.Infof("Using OIDC config ID: %s", input.OidcConfigId)
	}

	// --tags is OCM-registered as a string slice, so registerIfNew skips the Seaplane
	// flag and input.Tags stays empty. Bridge args.tags into spec.tags, which the
	// Platform API applies to the AWS resources created for this cluster.
	if input.Tags == "" {
		tags, err := parseSeaplaneClusterTags(args.tags)
		if err != nil {
			return err
		}
		if len(tags) > 0 {
			encoded, err := json.Marshal(tags)
			if err != nil {
				return fmt.Errorf("failed to encode --tags: %w", err)
			}
			input.Tags = string(encoded)
		}
	}

	// --properties is OCM-registered (hidden) as a string slice, so registerIfNew skips the
	// Platform API flag and input.Properties stays empty. Bridge args.properties into
	// spec.properties, mirroring v1's key[:value] syntax (bare keys default to "true").
	// This carries well-known keys such as zero_egress to the Platform API.
	if input.Properties == "" && len(args.properties) > 0 {
		props, err := parseSeaplaneClusterProperties(args.properties)
		if err != nil {
			return err
		}
		if len(props) > 0 {
			encoded, err := json.Marshal(props)
			if err != nil {
				return fmt.Errorf("failed to encode --properties: %w", err)
			}
			input.Properties = string(encoded)
		}
	}

	// Derive VPC ID and availability zone from the subnet.
	subnetOut, err := h.describeSubnets(ctx, r.AWSConfig, input.SubnetID)
	if err != nil {
		return fmt.Errorf("failed to describe subnet %q: %w", input.SubnetID, err)
	}
	if len(subnetOut.Subnets) == 0 {
		return fmt.Errorf("subnet %q not found", input.SubnetID)
	}
	if err := validateSeaplaneSubnets(args.machineCIDR, args.serviceCIDR, subnetOut.Subnets); err != nil {
		return err
	}
	input.VPC = awssdk.ToString(subnetOut.Subnets[0].VpcId)
	if input.VPC == "" {
		return fmt.Errorf("subnet %q has no VPC ID", input.SubnetID)
	}
	input.Zone = awssdk.ToString(subnetOut.Subnets[0].AvailabilityZone)
	if input.Zone == "" {
		return fmt.Errorf("subnet %q has no availability zone", input.SubnetID)
	}

	input.Region = r.Region

	// Convert individual networking flags to JSON format if provided
	if err := convertNetworkingFlags(input); err != nil {
		return err
	}
	if err := convertAutoscalerFlags(h.cmd, input); err != nil {
		return err
	}

	return nil
}

// validateSeaplaneSubnets ensures the selected subnet is usable with the requested
// machine and service networks, matching the subnet filtering performed by the v1 flow.
func validateSeaplaneSubnets(
	machineCIDR, serviceCIDR net.IPNet,
	subnets []ec2types.Subnet,
) error {
	if isEmptyCIDR(&machineCIDR) {
		return nil
	}

	for _, subnet := range subnets {
		if subnet.CidrBlock == nil {
			return fmt.Errorf("subnet %q has no CIDR block", awssdk.ToString(subnet.SubnetId))
		}
		subnetIP, subnetNetwork, err := net.ParseCIDR(awssdk.ToString(subnet.CidrBlock))
		if err != nil {
			return fmt.Errorf("unable to parse subnet CIDR: %w", err)
		}
		if !isValidCidrRange(subnetIP, subnetNetwork, &machineCIDR, &serviceCIDR) {
			//nolint:staticcheck // Preserve the v1 validation message.
			return fmt.Errorf(
				"All Hosted Control Plane clusters need a pre-configured VPC. Please check: %s",
				createVpcForHcpDoc,
			)
		}
	}

	return nil
}

func convertAutoscalerFlags(cmd *cobra.Command, input *seaplanepathbind.ClusterCreateInput) error {
	if cmd == nil || input == nil {
		return nil
	}
	// Depending on registration order, the generated Seaplane flags may bind
	// directly to input instead of the legacy autoscalerArgs structure. Merge
	// both sources before using the shared validation/conversion helper.
	effectiveArgs := clusterautoscaler.AutoscalerArgs{}
	if autoscalerArgs != nil {
		effectiveArgs = *autoscalerArgs
	}
	if input.MaxNodeProvisionTime != "" {
		effectiveArgs.MaxNodeProvisionTime = input.MaxNodeProvisionTime
	}
	if input.MaxNodesTotal != nil {
		effectiveArgs.ResourceLimits.MaxNodesTotal = int(*input.MaxNodesTotal)
	}
	if input.MaxPodGracePeriod != nil {
		effectiveArgs.MaxPodGracePeriod = int(*input.MaxPodGracePeriod)
	}
	if input.PodPriorityThreshold != nil {
		effectiveArgs.PodPriorityThreshold = int(*input.PodPriorityThreshold)
	}
	if !clusterautoscaler.IsAutoscalerSetViaCLI(cmd.Flags(), clusterAutoscalerFlagsPrefix) {
		return nil
	}
	supported, err := clusterautoscaler.ValidateAutoscalerFlagsForHostedCp(
		clusterAutoscalerFlagsPrefix, cmd)
	if !supported || err != nil {
		return err
	}
	changes := clusterautoscaler.SeaplaneAutoscalingChanges{
		MaxNodeProvisionTime: cmd.Flags().Changed(clusterAutoscalerFlagsPrefix + "max-node-provision-time"),
		MaxNodesTotal:        cmd.Flags().Changed(clusterAutoscalerFlagsPrefix + "max-nodes-total"),
		MaxPodGracePeriod:    cmd.Flags().Changed(clusterAutoscalerFlagsPrefix + "max-pod-grace-period"),
		PodPriorityThreshold: cmd.Flags().Changed(clusterAutoscalerFlagsPrefix + "pod-priority-threshold"),
	}
	config, err := clusterautoscaler.BuildSeaplaneAutoscalingConfig(
		&effectiveArgs, clusterAutoscalerFlagsPrefix, changes)
	if err != nil || config == nil {
		return err
	}
	if config.MaxNodeProvisionTime != nil {
		input.MaxNodeProvisionTime = *config.MaxNodeProvisionTime
	}
	input.MaxNodesTotal = config.MaxNodesTotal
	input.MaxPodGracePeriod = config.MaxPodGracePeriod
	input.PodPriorityThreshold = config.PodPriorityThreshold

	return nil
}

func validateSeaplaneClusterProxyFlags() error {
	if err := ocm.ValidateHTTPProxy(args.httpProxy); err != nil {
		return err
	}
	if err := ocm.ValidateHTTPSProxy(args.httpsProxy); err != nil {
		return err
	}
	if len(args.noProxySlice) > 0 {
		duplicate, found := rosaaws.HasDuplicates(args.noProxySlice)
		if found {
			//nolint:staticcheck // Preserve the v1 validation message.
			return fmt.Errorf("Invalid no-proxy list, duplicate key '%s' found", duplicate)
		}
		for _, domain := range args.noProxySlice {
			if err := rosaaws.UserNoProxyValidator(domain); err != nil {
				return err
			}
		}
		if args.httpProxy == "" && args.httpsProxy == "" {
			//nolint:staticcheck // Preserve the v1 validation message.
			return fmt.Errorf("Expected at least one of the following: http-proxy, https-proxy")
		}
	}
	return ocm.ValidateAdditionalTrustBundle(args.additionalTrustBundleFile)
}

func setAdditionalAllowedPrincipals(input *seaplanepathbind.ClusterCreateInput) error {
	if len(args.additionalAllowedPrincipals) == 0 {
		return nil
	}
	if err := roles.ValidateAdditionalAllowedPrincipals(args.additionalAllowedPrincipals); err != nil {
		return err
	}

	encodedPrincipals, err := json.Marshal(args.additionalAllowedPrincipals)
	if err != nil {
		return fmt.Errorf("failed to encode additional allowed principals: %w", err)
	}
	input.AdditionalAllowedPrincipals = string(encodedPrincipals)
	return nil
}

func (h *seaplaneClusterCreate) PostExpand(
	_ context.Context,
	r *rosa.Runtime,
	input *seaplanepathbind.ClusterCreateInput,
	obj *v1alpha1.Cluster,
) error {
	obj.Spec.HostedCluster.Platform.Type = hypershiftv1beta1.AWSPlatform
	// The current SDK marks DNS as service-set and has no generated create inputs.
	// The custom DNS API allows a reserved domain and its private hosted zone.
	obj.Spec.HostedCluster.DNS.BaseDomain = strings.TrimSpace(args.baseDomain)
	obj.Spec.HostedCluster.DNS.PrivateZoneID = args.privateHostedZoneID
	obj.Spec.HostedCluster.Platform.AWS.RolesRef =
		seaplane.ComputeRolesRef(input.OperatorRolesPrefix, r.Creator.AccountID, r.Creator.Partition)

	return nil
}

func (h *seaplaneClusterCreate) PostResponse(_ context.Context, r *rosa.Runtime, cluster *v1alpha1.Cluster) error {
	r.Reporter.Infof("Cluster %q created with ID %q", cluster.Name, string(cluster.UID))
	return nil
}

// parseSeaplaneClusterProperties converts the existing ROSA --properties syntax
// into the map the Platform API expects on spec.properties. Entries use
// key[:value] syntax; a bare key defaults to "true" (v1 parity). Spaces around
// the key and value are ignored so values like "zero_egress: true" still map to
// the well-known key.
func parseSeaplaneClusterProperties(input []string) (map[string]string, error) {
	if len(input) == 0 {
		return nil, nil
	}
	props := make(map[string]string, len(input))
	for _, entry := range input {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			return nil, fmt.Errorf("invalid property %q: empty entry", entry)
		}
		key, value, found := strings.Cut(entry, ":")
		key = strings.TrimSpace(key)
		if !found {
			value = "true"
		} else {
			value = strings.TrimSpace(value)
		}
		if key == "" {
			return nil, fmt.Errorf("invalid property %q: key is empty", entry)
		}
		props[key] = value
	}
	return props, nil
}

// parseSeaplaneClusterTags converts the existing ROSA --tags syntax into the
// map the Platform API expects on spec.tags.
func parseSeaplaneClusterTags(input []string) (map[string]string, error) {
	if len(input) == 0 {
		return nil, nil
	}
	tags, err := rosaaws.ParseUserTags(input, rosaaws.UserTagOptions{})
	if err != nil {
		return nil, fmt.Errorf("invalid cluster AWS tags: %w", err)
	}
	if len(tags) > maxSeaplaneClusterTags {
		return nil, fmt.Errorf("invalid cluster AWS tags: a maximum of %d tags is supported, got %d",
			maxSeaplaneClusterTags, len(tags))
	}
	return tags, nil
}

// convertNetworkingFlags converts individual networking flags (--machine-cidr, --service-cidr,
// --pod-cidr, --host-prefix) into the JSON format expected by the V2 API.
func convertNetworkingFlags(input *seaplanepathbind.ClusterCreateInput) error {
	// Only convert if the JSON flags are not already set
	if input.MachineNetwork == "" && !isEmptyCIDR(&args.machineCIDR) {
		input.MachineNetwork = fmt.Sprintf(`[{"cidr":"%s"}]`, args.machineCIDR.String())
	}

	if input.ServiceNetwork == "" && !isEmptyCIDR(&args.serviceCIDR) {
		input.ServiceNetwork = fmt.Sprintf(`[{"cidr":"%s"}]`, args.serviceCIDR.String())
	}

	if input.ClusterNetwork == "" && !isEmptyCIDR(&args.podCIDR) {
		// ClusterNetwork includes both CIDR and hostPrefix
		hostPrefix := args.hostPrefix
		if hostPrefix == 0 {
			hostPrefix = 23 // default host prefix
		}
		input.ClusterNetwork = fmt.Sprintf(`[{"cidr":"%s","hostPrefix":%d}]`, args.podCIDR.String(), hostPrefix)
	}

	if args.noCni {
		input.NetworkType = "Other"
	} else if args.networkType != "" {
		input.NetworkType = args.networkType
	}

	// Set allowed CIDR blocks (default to open if not specified)
	if input.AllowedCIDRBlocks == "" {
		input.AllowedCIDRBlocks = `["0.0.0.0/0"]`
	}

	return nil
}

func validateSeaplaneNetworkType(networkType string) error {
	if networkType == "" || networkType == ocm.NetworkTypeOvn {
		return nil
	}
	return fmt.Errorf("expected a valid network type. Valid values: [%s]", ocm.NetworkTypeOvn)
}

func encodeSeaplaneClusterCapabilities(flagName, value string) (string, error) {
	if strings.TrimSpace(value) == "" {
		return "", nil
	}

	validCapabilities := []hypershiftv1beta1.OptionalCapability{
		hypershiftv1beta1.ImageRegistryCapability,
		hypershiftv1beta1.OpenShiftSamplesCapability,
		hypershiftv1beta1.InsightsCapability,
		hypershiftv1beta1.BaremetalCapability,
		hypershiftv1beta1.ConsoleCapability,
		hypershiftv1beta1.NodeTuningCapability,
		hypershiftv1beta1.IngressCapability,
	}
	validCapabilitySet := make(map[hypershiftv1beta1.OptionalCapability]struct{}, len(validCapabilities))
	for _, capability := range validCapabilities {
		validCapabilitySet[capability] = struct{}{}
	}

	capabilities := strings.Split(value, ",")
	seen := make(map[string]struct{}, len(capabilities))
	deduped := make([]string, 0, len(capabilities))
	for _, rawCapability := range capabilities {
		capability := hypershiftv1beta1.OptionalCapability(strings.TrimSpace(rawCapability))
		if capability == "" {
			return "", fmt.Errorf("--%s must be a comma-separated list of cluster capabilities", flagName)
		}
		if _, valid := validCapabilitySet[capability]; !valid {
			validValues := make([]string, 0, len(validCapabilities))
			for _, validCapability := range validCapabilities {
				validValues = append(validValues, string(validCapability))
			}
			return "", fmt.Errorf("invalid capability %q for --%s; valid values are: %s",
				capability, flagName, strings.Join(validValues, ", "))
		}
		if _, duplicate := seen[string(capability)]; duplicate {
			continue
		}
		seen[string(capability)] = struct{}{}
		deduped = append(deduped, string(capability))
	}

	encoded, err := json.Marshal(deduped)
	if err != nil {
		return "", fmt.Errorf("failed to encode --%s: %w", flagName, err)
	}
	return string(encoded), nil
}

// isEmptyCIDR checks if a CIDR is empty (all zeros)
func isEmptyCIDR(cidr interface{ String() string }) bool {
	s := cidr.String()
	return s == "" || s == "<nil>"
}

// validateSeaplaneNetwork applies the create-time CIDR checks used by the
// Platform API flow before any AWS or Platform API request is made.
func validateSeaplaneNetwork(
	machineCIDR, serviceCIDR, podCIDR net.IPNet,
	multiAZ bool,
	hostPrefix int,
) error {
	if !isEmptyCIDR(&serviceCIDR) && !isEmptyCIDR(&podCIDR) &&
		(serviceCIDR.Contains(podCIDR.IP) || podCIDR.Contains(serviceCIDR.IP)) {
		//nolint:staticcheck // Preserve the v1 validation message.
		return fmt.Errorf("Service CIDR '%s' and pod CIDR '%s' overlap", serviceCIDR.String(), podCIDR.String())
	}

	if !isEmptyCIDR(&machineCIDR) {
		prefix, _ := machineCIDR.Mask.Size()
		maxPrefix := 25
		if multiAZ {
			maxPrefix = 24
		}
		if prefix < 16 || prefix > maxPrefix {
			//nolint:staticcheck // Preserve the v1 validation message.
			return fmt.Errorf("The allowed block size must be between a /16 netmask and /%d", maxPrefix)
		}
	}

	if !isEmptyCIDR(&serviceCIDR) {
		prefix, _ := serviceCIDR.Mask.Size()
		if prefix > 24 {
			//nolint:staticcheck // Preserve the v1 validation message.
			return fmt.Errorf("Service CIDR value range is too small for correct provisioning.")
		}
	}

	if !isEmptyCIDR(&podCIDR) {
		prefix, _ := podCIDR.Mask.Size()
		maxPrefix := hostPrefix
		if maxPrefix == 0 {
			maxPrefix = HostPrefixMin
		}
		if prefix > maxPrefix {
			//nolint:staticcheck // Preserve the v1 validation message.
			return fmt.Errorf("Pod CIDR value range is too small for correct provisioning")
		}
	}

	return hostPrefixValidator(hostPrefix)
}
