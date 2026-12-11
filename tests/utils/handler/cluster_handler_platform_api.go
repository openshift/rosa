// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package handler

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	ginkgo "github.com/onsi/ginkgo/v2"
	v1alpha1 "github.com/openshift-online/rosa-seaplane-api/api/v1alpha1/public"

	"github.com/openshift/rosa/pkg/seaplane"
	"github.com/openshift/rosa/tests/ci/config"
	ClusterConfigure "github.com/openshift/rosa/tests/utils/config"
	"github.com/openshift/rosa/tests/utils/constants"
	"github.com/openshift/rosa/tests/utils/helper"
	"github.com/openshift/rosa/tests/utils/log"
)

const rosaAutoConfirmFlag = "-y" // skip interactive rosa prompts in FVT

const seaplaneCustomKMSError = "seaplane e2e setup does not support custom KMS keys; " +
	"set kms_key and etcd_kms to false"

func (ch *clusterHandler) generateSeaplaneCreateFlags() ([]string, error) {
	ch.seaplaneFlagsMu.Lock()
	defer ch.seaplaneFlagsMu.Unlock()
	if ch.seaplaneFlagsSet {
		return append([]string(nil), ch.seaplaneFlags...), nil
	}
	flags, err := ch.buildSeaplaneCreateFlags()
	if err != nil {
		return nil, err
	}
	ch.seaplaneFlags = append([]string(nil), flags...)
	ch.seaplaneFlagsSet = true
	return flags, nil
}

func (ch *clusterHandler) buildSeaplaneCreateFlags() ([]string, error) {
	if ch.profile.ClusterConfig.KMSKey || ch.profile.ClusterConfig.EtcdKMS {
		return nil, errors.New(seaplaneCustomKMSError)
	}
	clusterName := strings.TrimSpace(os.Getenv("CLUSTER_NAME"))
	if clusterName == "" {
		return nil, errors.New("CLUSTER_NAME is required and must be ≤18 chars")
	}
	if len(clusterName) > 18 {
		return nil, fmt.Errorf("CLUSTER_NAME %q is %d chars, exceeding the 18-char Platform API limit",
			clusterName, len(clusterName))
	}
	ch.profile.ClusterConfig.Name = clusterName
	ch.clusterConfig.Name = clusterName

	flags := []string{rosaAutoConfirmFlag}

	releaseImage, err := resolvePlatformAPIReleaseImage(ch.profile.Version)
	if err != nil {
		return nil, err
	}
	flags = append(flags, "--version", releaseImage)
	ch.clusterConfig.Version = &ClusterConfigure.Version{
		RawID: releaseImage, VersionRequirement: releaseImage,
	}
	if ch.profile.ChannelGroup != "" {
		if ch.clusterConfig.Version == nil {
			ch.clusterConfig.Version = &ClusterConfigure.Version{}
		}
		ch.clusterConfig.Version.ChannelGroup = ch.profile.ChannelGroup
	}
	if versionRequirement := platformAPIVersionRequirement(ch.profile.Version); versionRequirement != "" &&
		ch.clusterConfig.Version != nil {
		ch.clusterConfig.Version.VersionRequirement = versionRequirement
	}

	if r := ch.profile.Region; r != "" {
		flags = append(flags, "--region", r)
		ch.clusterConfig.Region = r
	}

	prefix := helper.TrimNameByLength(clusterName, constants.MaxRolePrefixLength)
	flags = append(flags, "--operator-roles-prefix", prefix)
	ch.clusterConfig.Sts = true
	ch.clusterConfig.Aws = &ClusterConfigure.AWS{Sts: ClusterConfigure.Sts{OperatorRolesPrefix: prefix}}

	if ch.profile.ClusterConfig.OIDCConfig != "" {
		oidcConfigPrefix := helper.TrimNameByLength(clusterName, constants.MaxOIDCConfigPrefixLength)
		log.Logger.Infof("Preparing %s OIDC config with prefix %s for Platform API",
			ch.profile.ClusterConfig.OIDCConfig, oidcConfigPrefix)
		oidcConfigID, err := ch.resourcesHandler.PrepareOIDCConfig(
			ch.profile.ClusterConfig.OIDCConfig, "", oidcConfigPrefix,
		)
		if err != nil {
			return flags, err
		}
		flags = append(flags, "--oidc-config-id", oidcConfigID)
		ch.clusterConfig.Aws.Sts.OidcConfigID = oidcConfigID

		if !ch.profile.ClusterConfig.ManualCreationMode {
			err = ch.resourcesHandler.PrepareOperatorRolesByOIDCConfig(
				prefix, oidcConfigID, "", "", "", true, ch.profile.ChannelGroup,
			)
			if err != nil {
				return flags, err
			}
		}
	}

	if ch.profile.ClusterConfig.AdditionalPrincipals {
		awsClient, err := ch.resourcesHandler.GetAWSClient(false)
		if err != nil {
			return flags, err
		}
		partition := platformAPIPartitionFromARN(awsClient.Arn)
		controlPlaneOperatorRoleArn := fmt.Sprintf(
			"arn:%s:iam::%s:role/%s-%s",
			partition, awsClient.AccountID, prefix, seaplane.SuffixControlPlaneOperator,
		)
		additionalPrincipalRoleName := fmt.Sprintf("%s-%s", prefix, "additional-principal-role")
		additionalPrincipalRoleArn, err := ch.resourcesHandler.PrepareAdditionalPrincipalsRole(
			additionalPrincipalRoleName, controlPlaneOperatorRoleArn,
		)
		if err != nil {
			return flags, err
		}
		flags = append(flags, "--additional-allowed-principals", additionalPrincipalRoleArn)
		ch.clusterConfig.AdditionalPrincipals = additionalPrincipalRoleArn
	}

	if ch.profile.ClusterConfig.BYOVPC {
		subnetIDs, err := prepareBYOVPCSubnets(ch.resourcesHandler, clusterName, ch.profile, ch.clusterConfig)
		if err != nil {
			return flags, err
		}
		flags = append(flags, "--subnet-ids", subnetIDs)
		if waitErr := waitForSubnetsVisibleFromAccount(
			ch.resourcesHandler, helper.RemoveFromStringSlice(strings.Split(subnetIDs, ","), ""),
		); waitErr != nil {
			return flags, waitErr
		}
		if err := preparePlatformAPIPreCreateInfra(ch.resourcesHandler, clusterName); err != nil {
			return flags, err
		}
	}

	pc := ch.profile.ClusterConfig
	if pc.ZeroEgress {
		if err := ch.resourcesHandler.PrepareZeroEgressResources(); err != nil {
			return flags, err
		}
		flags = append(flags, "--properties", fmt.Sprintf("zero_egress:%v", pc.ZeroEgress))
		ch.clusterConfig.Properties = &ClusterConfigure.Properties{
			ZeroEgress: pc.ZeroEgress,
		}
	}
	if pc.HCP {
		flags = append(flags, "--hosted-cp")
	}
	if pc.MultiAZ {
		flags = append(flags, "--multi-az")
		ch.clusterConfig.MultiAZ = pc.MultiAZ
	}
	if pc.Private {
		flags = append(flags, "--endpoint-access", "Private")
		ch.clusterConfig.Private = pc.Private
	}
	if pc.DefaultIngressPrivate {
		ch.clusterConfig.DefaultIngressPrivate = pc.DefaultIngressPrivate
	}
	ch.clusterConfig.Nodes = &ClusterConfigure.Nodes{}
	if t := pc.InstanceType; t != "" {
		flags = append(flags, "--compute-machine-type", t)
		ch.clusterConfig.Nodes.ComputeInstanceType = t
	}
	if pc.VolumeSize != 0 {
		ch.clusterConfig.WorkerDiskSize = fmt.Sprintf("%dGiB", pc.VolumeSize)
	}
	if pc.SchedulerProfile != "" {
		flags = append(flags, "--scheduler-profile", pc.SchedulerProfile)
	}
	if pc.DisableCapabilities != "" {
		flags = append(flags, "--disable-cluster-capabilities", pc.DisableCapabilities)
	}
	if pc.RegistriesConfig {
		certificate, err := helper.CreatePEMCertificate()
		if err != nil {
			return flags, err
		}
		caFile := filepath.Join(config.Test.OutputDir, clusterName+"-registry-ca.json")
		if _, err := helper.CreateFileWithContent(caFile, map[string]string{"test.io": certificate}); err != nil {
			return flags, err
		}
		flags = append(flags,
			"--registry-config-additional-trusted-ca", caFile,
			"--registry-config-insecure-registries", "test.com,*.example",
			"--registry-config-allowed-registries-for-import", "quay.io:false,test.com:true",
		)
		if pc.AllowedRegistries {
			// The API requires these exact platform registry entries in allowlist mode.
			flags = append(flags, "--registry-config-allowed-registries",
				"image-registry.openshift-image-registry.svc:5000,quay.io,registry.redhat.io,registry.access.redhat.com")
		} else if pc.BlockedRegistries {
			flags = append(flags, "--registry-config-blocked-registries", "blocked.example.com,*.test")
		}
		ch.clusterConfig.RegistryConfig = true
	}

	log.Logger.Info("V2 Add Networking defaults.")
	// V2 always set networking defaults
	networking := &ClusterConfigure.Networking{
		MachineCIDR: "10.0.0.0/16",
		PodCIDR:     "10.128.0.0/14",
		ServiceCIDR: "172.31.0.0/24",
		HostPrefix:  "23",
	}
	flags = append(flags,
		"--machine-cidr", networking.MachineCIDR, // Placeholder, it should be vpc CIDR
		"--service-cidr", networking.ServiceCIDR,
		"--pod-cidr", networking.PodCIDR,
		"--host-prefix", networking.HostPrefix,
	)
	ch.clusterConfig.Networking = networking
	log.Logger.Info("V2 Add Networking.Type")
	if pc.NetworkType == "other" {
		flags = append(flags, "--no-cni")
		ch.clusterConfig.Networking.Type = "Other"
	} else {
		ch.clusterConfig.Networking.Type = "OVNKubernetes"
	}

	if pc.ProxyEnabled {
		proxyName := ch.resourcesHandler.vpc.VPCName
		if proxyName == "" {
			proxyName = clusterName
		}
		var proxy *ProxyDetail
		var err error
		if pc.ProxyType == "auth" {
			log.Logger.Infof("Proxy auth is enabled. Going to generate the user and password and record in %s",
				config.Test.ProxyAuthFile)
			username := "proxyuser"
			password := helper.GenerateRandomString(10)
			_, err = helper.CreateFileWithContent(config.Test.ProxyAuthFile, fmt.Sprintf("%s:%s", username, password))
			if err != nil {
				return flags, err
			}
			proxy, err = ch.resourcesHandler.PrepareProxyWithAuth(
				ch.profile.Region, proxyName, config.Test.OutputDir,
				config.Test.ProxyCABundleFile, username, password)
		} else {
			proxy, err = ch.resourcesHandler.
				PrepareProxy(ch.profile.Region, proxyName, config.Test.OutputDir, config.Test.ProxyCABundleFile)
		}
		if err != nil {
			return flags, err
		}

		ch.clusterConfig.Proxy = &ClusterConfigure.Proxy{
			Enabled:         pc.ProxyEnabled,
			Http:            proxy.HTTPProxy,
			Https:           proxy.HTTPsProxy,
			NoProxy:         proxy.NoProxy,
			TrustBundleFile: proxy.CABundleFilePath,
		}
		flags = append(flags,
			"--http-proxy", proxy.HTTPProxy,
			"--https-proxy", proxy.HTTPsProxy,
			"--no-proxy", proxy.NoProxy,
			"--additional-trust-bundle-file", proxy.CABundleFilePath,
		)
	}

	return flags, ch.saveToFile()
}

func resolvePlatformAPIReleaseImage(profileVersion string) (string, error) {
	if v := strings.TrimSpace(os.Getenv("SEAPLANE_VERSION")); v != "" {
		return v, nil
	}
	if v := strings.TrimSpace(os.Getenv("OCP_IMAGE")); v != "" {
		return v, nil
	}
	if version := strings.TrimSpace(profileVersion); version != "" {
		if constants.VersionRawPattern.MatchString(version) {
			return version, nil
		}
		return "", fmt.Errorf(
			"profile version %q is not an OCP release image pullspec; set SEAPLANE_VERSION or OCP_IMAGE to a full pullspec",
			version,
		)
	}
	return "", errors.New("seaplane cluster creation requires an OCP release image; set SEAPLANE_VERSION or OCP_IMAGE to a full pullspec")
}

func platformAPIVersionRequirement(profileVersion string) string {
	if version := strings.TrimSpace(os.Getenv("SEAPLANE_VERSION")); version != "" {
		return version
	}
	if image := strings.TrimSpace(os.Getenv("OCP_IMAGE")); image != "" {
		return image
	}
	return strings.TrimSpace(profileVersion)
}

func prepareBYOVPCSubnets(
	rh *resourcesHandler, name string, profile *Profile, cfg *ClusterConfigure.ClusterConfig,
) (string, error) {
	cidr := constants.DefaultVPCCIDRValue
	if profile.ClusterConfig.NetworkingSet && cfg.Networking != nil && cfg.Networking.MachineCIDR != "" {
		cidr = cfg.Networking.MachineCIDR
	}

	vpcName := helper.TrimNameByLength(name, 20)
	if _, err := rh.PrepareVPC(vpcName, cidr, false, profile.ClusterConfig.SharedVPC); err != nil {
		return "", err
	}

	zones := helper.RemoveFromStringSlice(strings.Split(profile.ClusterConfig.Zones, ","), "")
	subnets, err := rh.PrepareSubnets(zones, profile.ClusterConfig.MultiAZ)
	if err != nil {
		return "", err
	}

	cfg.Subnets = &ClusterConfigure.Subnets{
		PrivateSubnetIds: strings.Join(subnets["private"], ","),
		PublicSubnetIds:  strings.Join(subnets["public"], ","),
	}

	return strings.Join(append(subnets["private"], subnets["public"]...), ","), nil
}

func preparePlatformAPIPreCreateInfra(rh *resourcesHandler, clusterName string) error {
	if rh.vpc == nil {
		return fmt.Errorf("VPC required before Platform API pre-create infrastructure")
	}
	if _, err := rh.preparePlatformAPIHostedZone(clusterName+".hypershift.local", rh.vpc.VpcID); err != nil {
		return err
	}
	return rh.preparePlatformAPIWorkerSecurityGroup(clusterName)
}

func (ch *clusterHandler) waitForSeaplaneClusterReady(timeoutMin int) error {
	clusterKey := ch.clusterDetail.ClusterName
	if clusterKey == "" {
		clusterKey = ch.profile.ClusterConfig.Name
	}
	if clusterKey == "" {
		return errors.New("no cluster name defined to wait for")
	}
	// Ginkgo buffers its writer in normal mode; tee readiness updates to stdout
	// so long Seaplane provisioning waits provide live feedback.
	_, reporterConfig := ginkgo.GinkgoConfiguration()
	if !reporterConfig.Verbose && !reporterConfig.VeryVerbose {
		ginkgo.GinkgoWriter.TeeTo(os.Stdout)
		defer ginkgo.GinkgoWriter.ClearTeeWriters()
	}

	defer func() {
		log.Logger.Info("Going to record the necessary information")
		ch.saveToFile()
	}()

	clusterService := ch.rosaClient.Cluster
	startTime := time.Now()
	endTime := startTime.Add(time.Duration(timeoutMin) * time.Minute)
	log.Logger.Infof("Waiting for Seaplane cluster %s to become Ready (timeout %d minutes)", clusterKey, timeoutMin)
	for time.Now().Before(endTime) {
		description, err := clusterService.DescribeClusterAndReflect(clusterKey)
		if err != nil {
			return err
		}
		ch.clusterDetail.ClusterID = description.ID
		ch.clusterDetail.APIURL = description.APIURL
		ch.clusterDetail.ConsoleURL = description.ConsoleURL
		ch.clusterDetail.InfraID = description.InfraID

		phase := strings.TrimSpace(description.State)
		// Normalize to lowercase for case-insensitive comparison (V2 API returns lowercase)
		phaseLower := strings.ToLower(phase)
		switch phaseLower {
		case strings.ToLower(string(v1alpha1.ClusterPhaseReady)):
			log.Logger.Infof("Cluster %s is ready now.", clusterKey)
			if ch.profile.ClusterConfig.NetworkType == "other" {
				// A no-CNI cluster requires a customer-provided network plugin before
				// node pools can be provisioned. Leave node-pool creation to the test
				// or environment that configures that network plugin.
				log.Logger.Infof("Skipping default Seaplane node-pool creation for no-CNI cluster %s", clusterKey)
				ch.recordSeaplaneClusterVersion(clusterKey)
				return nil
			}
			if err := ch.createSeaplaneNodePoolsAfterReady(); err != nil {
				return err
			}
			ch.recordSeaplaneClusterVersion(clusterKey)
			return nil
		case strings.ToLower(string(v1alpha1.ClusterPhaseDeleting)):
			return fmt.Errorf("cluster %s is %s now. Cannot wait for it ready", clusterKey, phase)
		case strings.ToLower(string(v1alpha1.ClusterPhaseWaitingForPlacement)),
			strings.ToLower(string(v1alpha1.ClusterPhaseProvisioning)), "":
			log.Logger.Infof("Cluster %s is in phase %q after %s; waiting for Ready",
				clusterKey, phase, time.Since(startTime).Round(time.Second))
			time.Sleep(2 * time.Minute)
		default:
			return fmt.Errorf("unknown cluster phase %q", phase)
		}
	}

	return fmt.Errorf("timeout for cluster ready waiting after %d mins", timeoutMin)
}

func seaplaneNodePoolReplicas(pc *ClusterConfig, poolCount int) (int, error) {
	if pc.Autoscale {
		return 0, errors.New("seaplane e2e setup does not support autoscaled default node pools")
	}
	n := 2
	if poolCount > 1 {
		n = 1
	}
	if pc.WorkerPoolReplicas != 0 {
		n = pc.WorkerPoolReplicas
	}
	return n, nil
}

func (ch *clusterHandler) createSeaplaneNodePoolsAfterReady() error {
	clusterKey := ch.clusterDetail.ClusterID
	if clusterKey == "" {
		clusterKey = ch.clusterDetail.ClusterName
	}
	if clusterKey == "" {
		return errors.New("missing cluster key for node pool creation")
	}

	pc := ch.profile.ClusterConfig
	instanceType := pc.InstanceType
	if instanceType == "" {
		instanceType = "m5.xlarge"
	}
	if ch.clusterConfig.Subnets == nil {
		return fmt.Errorf("no private subnets in cluster-config; cannot create node pools")
	}
	subnets := helper.ParseCommaSeparatedStrings(ch.clusterConfig.Subnets.PrivateSubnetIds)
	if len(subnets) == 0 {
		return fmt.Errorf("no private subnets in cluster-config; cannot create node pools")
	}

	poolNames := []string{"workers"}
	if pc.MultiAZ && len(subnets) > 1 {
		poolNames = make([]string, 0, len(subnets))
		for i := range subnets {
			poolNames = append(poolNames, fmt.Sprintf("workers-%d", i))
		}
	}
	replicas, err := seaplaneNodePoolReplicas(pc, len(poolNames))
	if err != nil {
		return err
	}

	mp := ch.rosaClient.MachinePool
	for i, name := range poolNames {
		subnet := subnets[i]
		flags := []string{
			"--replicas", fmt.Sprintf("%d", replicas),
			"--instance-type", instanceType,
			"--subnet", subnet,
			"-y",
		}
		if ch.clusterConfig.WorkerDiskSize != "" {
			flags = append(flags, "--disk-size", ch.clusterConfig.WorkerDiskSize)
		}
		log.Logger.Infof("Creating Seaplane node pool %s on subnet %s", name, subnet)
		if _, err := mp.CreateMachinePool(clusterKey, name, flags...); err != nil {
			if strings.Contains(err.Error(), "already exists") {
				log.Logger.Infof("Seaplane node pool %s already exists, continuing", name)
				continue
			}
			return fmt.Errorf("create node pool %q: %w", name, err)
		}
	}

	return ch.waitForSeaplaneNodePools(clusterKey, poolNames)
}

// defaultSeaplaneNodePoolTimeoutMin is the fallback wait for node pools to
// reach Ready. The previous fixed 20 minutes expired while pools were still
// Provisioning on an ephemeral environment, so NODEPOOL_TIMEOUT makes it
// configurable the way CLUSTER_TIMEOUT already is for the cluster itself.
const defaultSeaplaneNodePoolTimeoutMin = 45

func seaplaneNodePoolTimeout(timeoutMin int) time.Duration {
	if timeoutMin <= 0 {
		timeoutMin = defaultSeaplaneNodePoolTimeoutMin
	}
	return time.Duration(timeoutMin) * time.Minute
}

func (ch *clusterHandler) waitForSeaplaneNodePools(clusterKey string, poolNames []string) error {
	startTime := time.Now()
	timeout := seaplaneNodePoolTimeout(config.Test.GlobalENV.NodePoolWaitingTime)
	end := startTime.Add(timeout)
	var lastErr error
	var lastPoolStates []string
	log.Logger.Infof("Waiting up to %s for %d Seaplane node pool(s) on cluster %s to become Ready",
		timeout, len(poolNames), clusterKey)
	for time.Now().Before(end) {
		lastErr = nil
		allReady := true
		poolStates := make([]string, 0, len(poolNames))
		for _, name := range poolNames {
			out, err := ch.rosaClient.MachinePool.DescribeMachinePool(clusterKey, name)
			if err != nil {
				lastErr = err
				allReady = false
				poolStates = append(poolStates, fmt.Sprintf("%s=unavailable", name))
				continue
			}
			nodePool, err := ch.rosaClient.MachinePool.ReflectNodePoolDescription(out)
			if err != nil {
				lastErr = err
				allReady = false
				poolStates = append(poolStates, fmt.Sprintf("%s=unavailable", name))
				continue
			}
			phase, state := seaplaneNodePoolStatus(nodePool.State, nodePool.Message)
			poolStates = append(poolStates, fmt.Sprintf("%s=%s", name, state))
			if phase != string(v1alpha1.NodePoolPhaseReady) {
				allReady = false
			}
		}
		if allReady {
			log.Logger.Infof("Seaplane node pools ready: %d", len(poolNames))
			return nil
		}
		log.Logger.Infof("Cluster %s node pool status after %s: %s; waiting for Ready",
			clusterKey, time.Since(startTime).Round(time.Second), strings.Join(poolStates, ", "))
		lastPoolStates = poolStates
		time.Sleep(30 * time.Second)
	}
	summary := strings.Join(lastPoolStates, ", ")
	if lastErr != nil {
		return fmt.Errorf("timeout waiting for %d node pool(s) on cluster %s; last observed: %s: %w",
			len(poolNames), clusterKey, summary, lastErr)
	}
	return fmt.Errorf("timeout waiting for %d node pool(s) on cluster %s; last observed: %s",
		len(poolNames), clusterKey, summary)
}

func seaplaneNodePoolStatus(state, message string) (phase, summary string) {
	phase = strings.TrimSpace(state)
	if phase == "" {
		phase = "unknown"
	}
	summary = phase
	if details := compactSeaplaneNodePoolConditions(message); details != "" {
		summary = fmt.Sprintf("%s (%s)", phase, details)
	}
	return phase, summary
}

func compactSeaplaneNodePoolConditions(message string) string {
	compact := strings.Join(strings.Fields(message), " ")
	const maxLength = 300
	if len(compact) > maxLength {
		return compact[:maxLength-3] + "..."
	}
	return compact
}

func (ch *clusterHandler) recordSeaplaneClusterVersion(clusterKey string) {
	v, err := ch.rosaClient.Cluster.GetClusterVersion(clusterKey)
	if err != nil {
		log.Logger.Warnf("Could not read cluster version for cluster-config: %v", err)
		return
	}
	if v.RawID == "" {
		return
	}
	ch.clusterConfig.Version = &v
	if ch.profile.ChannelGroup != "" {
		ch.clusterConfig.Version.ChannelGroup = ch.profile.ChannelGroup
	}
	if versionRequirement := platformAPIVersionRequirement(ch.profile.Version); versionRequirement != "" {
		ch.clusterConfig.Version.VersionRequirement = versionRequirement
	}
	_ = ch.saveToFile()
}
