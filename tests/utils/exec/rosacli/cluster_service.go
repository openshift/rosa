// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package rosacli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"k8s.io/apimachinery/pkg/util/wait"

	"github.com/openshift/rosa/tests/utils/config"
	"github.com/openshift/rosa/tests/utils/constants"
	"github.com/openshift/rosa/tests/utils/helper"
	"github.com/openshift/rosa/tests/utils/log"
)

const (
	// defaultUpgradeCompletionPollInterval and defaultUpgradeCompletionPollTimeout
	// are the fallbacks used when a caller passes no polling budget. They are
	// deliberately short so that an unset budget fails fast instead of holding a
	// suite open; callers waiting on a real upgrade pass their own values.
	defaultUpgradeCompletionPollInterval = time.Second
	defaultUpgradeCompletionPollTimeout  = time.Second

	// unknownUpgradeObservation is reported for a cluster value that was never
	// read, so a timeout says the cluster was never described instead of
	// suggesting it reported an empty version or state.
	unknownUpgradeObservation = "unknown"
)

type ClusterService interface {
	ResourcesCleaner

	DescribeCluster(clusterID string, flags ...string) (bytes.Buffer, error)
	ReflectClusterDescription(result bytes.Buffer) (*ClusterDescription, error)
	DescribeClusterAndReflect(clusterID string) (*ClusterDescription, error)
	List() (bytes.Buffer, error)
	Create(clusterName string, flags ...string) (bytes.Buffer, string, error)
	DeleteCluster(clusterID string, flags ...string) (bytes.Buffer, error)
	CreateDryRun(clusterName string, flags ...string) (bytes.Buffer, error)
	EditCluster(clusterID string, flags ...string) (bytes.Buffer, error)
	InstallLog(clusterID string, flags ...string) (bytes.Buffer, error)
	UnInstallLog(clusterID string, flags ...string) (bytes.Buffer, error)
	IsHostedCPCluster(clusterID string) (bool, error)
	IsSTSCluster(clusterID string) (bool, error)
	IsPrivateCluster(clusterID string) (bool, error)
	IsUsingReusableOIDCConfig(clusterID string) (bool, error)
	IsMultiArch(clusterID string) (bool, error)
	GetClusterVersion(clusterID string) (config.Version, error)
	IsBYOVPCCluster(clusterID string) (bool, error)
	IsExternalAuthenticationEnabled(clusterID string) (bool, error)
	IsLimitedSupport(clusterID string) (bool, error)
	DetectProxy(clusterDescription *ClusterDescription) (string, string, string)
	GetJSONClusterDescription(clusterID string) (*jsonData, error)
	// GetAdvertisedUpgradeTargets returns the cluster's current version and the
	// upgrade targets advertised for it, read from the cluster description so
	// that upgrade expectations do not come from the upgrade commands themselves.
	GetAdvertisedUpgradeTargets(clusterID string) (clusterVersion string, targets []string, err error)
	HibernateCluster(clusterID string, flags ...string) (bytes.Buffer, error)
	ResumeCluster(clusterID string, flags ...string) (bytes.Buffer, error)
	ReflectClusterList(result bytes.Buffer) (clusterList ClusterList, err error)
	WaitClusterStatus(clusterID string, status string, interval int, duration int) error
	WaitClusterDeleted(clusterID string, interval int, duration int) error
	WaitForClusterPassUninstalled(clusterID string, interval int, timeoutMin int) error
	WaitForClusterPassWaiting(clusterID string, interval int, timeoutMin int) error
	GetClusterName(clusterID string) (clusterName string, err error)
	// PrepareClusterForYStreamUpgrade ensures the cluster points at the next-minor
	// channel and returns the version/channel context needed for y-stream tests.
	PrepareClusterForYStreamUpgrade(clusterID string, channelGroup string) (*YStreamUpgradePreparation, error)
	// WaitForClusterUpgradeCompleted waits until the cluster reports targetVersion
	// and is ready again, which is what makes a scheduled upgrade an upgrade the
	// cluster actually completed.
	WaitForClusterUpgradeCompleted(
		clusterID string,
		targetVersion string,
		waitInterval time.Duration,
		waitTimeout time.Duration,
	) error
}

type clusterService struct {
	ResourcesService
}

// YStreamUpgradePreparation captures the cluster version and channel state used
// to prepare and diagnose y-stream upgrade discovery in tests.
type YStreamUpgradePreparation struct {
	ClusterVersion string
	CurrentChannel string
	DesiredChannel string
}

func NewClusterService(client *Client) ClusterService {
	return &clusterService{
		ResourcesService: ResourcesService{
			client: client,
		},
	}
}

// Struct for the 'rosa list cluster' output
type ClusterListItem struct {
	ID       string `yaml:"ID,omitempty"`
	Name     string `yaml:"NAME,omitempty"`
	State    string `yaml:"STATE,omitempty"`
	Topology string `yaml:"TOPOLOGY,omitempty"`
}
type ClusterList struct {
	Clusters []ClusterListItem `yaml:"Clusters,omitempty"`
}

type AutoNodeDescription struct {
	Mode string `yaml:"Mode,omitempty"`
	ARN  string `yaml:"IAM Role ARN,omitempty"`
}

func (an *AutoNodeDescription) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.ScalarNode {
		return value.Decode(&an.Mode)
	}
	if value.Kind == yaml.MappingNode {
		type plain AutoNodeDescription
		return value.Decode((*plain)(an))
	}
	return fmt.Errorf("unexpected YAML node kind %d for AutoNode", value.Kind)
}

// Struct for the 'rosa describe cluster' output
type ClusterDescription struct {
	Name                  string                   `yaml:"Name,omitempty"`
	ID                    string                   `yaml:"ID,omitempty"`
	ExternalID            string                   `yaml:"External ID,omitempty"`
	OpenshiftVersion      string                   `yaml:"OpenShift Version,omitempty"`
	ChannelGroup          string                   `yaml:"Channel Group,omitempty"`
	Channel               string                   `yaml:"Channel,omitempty"`
	DNS                   string                   `yaml:"DNS,omitempty"`
	AdditionalPrincipals  string                   `yaml:"Additional Principals,omitempty"`
	AWSAccount            string                   `yaml:"AWS Account,omitempty"`
	AWSBillingAccount     string                   `yaml:"AWS Billing Account,omitempty"`
	APIURL                string                   `yaml:"API URL,omitempty"`
	ConsoleURL            string                   `yaml:"Console URL,omitempty"`
	Region                string                   `yaml:"Region,omitempty"`
	MultiAZ               bool                     `yaml:"Multi-AZ,omitempty"`
	State                 string                   `yaml:"State,omitempty"`
	Private               string                   `yaml:"Private,omitempty"`
	Created               string                   `yaml:"Created,omitempty"`
	DetailsPage           string                   `yaml:"Details Page,omitempty"`
	ControlPlane          string                   `yaml:"Control Plane,omitempty"`
	ScheduledUpgrade      string                   `yaml:"Scheduled Upgrade,omitempty"`
	InfraID               string                   `yaml:"Infra ID,omitempty"`
	AdditionalTrustBundle string                   `yaml:"Additional trust bundle,omitempty"`
	Ec2MetadataHttpTokens string                   `yaml:"Ec2 Metadata Http Tokens,omitempty"`
	Availability          []map[string]string      `yaml:"Availability,omitempty"`
	Nodes                 []map[string]interface{} `yaml:"Nodes,omitempty"`
	Network               []map[string]string      `yaml:"Network,omitempty"`
	Proxy                 []map[string]string      `yaml:"Proxy,omitempty"`
	STSRoleArn            string                   `yaml:"Role (STS) ARN,omitempty"`
	// STSExternalID            string                   `yaml:"STS External ID,omitempty"`
	SupportRoleARN           string                   `yaml:"Support Role ARN,omitempty"`
	OperatorIAMRoles         []string                 `yaml:"Operator IAM Roles,omitempty"`
	InstanceIAMRoles         []map[string]string      `yaml:"Instance IAM Roles,omitempty"`
	ManagedPolicies          string                   `yaml:"Managed Policies,omitempty"`
	UserWorkloadMonitoring   string                   `yaml:"User Workload Monitoring,omitempty"`
	FIPSMod                  string                   `yaml:"FIPS mode,omitempty"`
	OIDCEndpointURL          string                   `yaml:"OIDC Endpoint URL,omitempty"`
	PrivateHostedZone        []map[string]string      `yaml:"Private Hosted Zone,omitempty"`
	AuditLogForwarding       string                   `yaml:"Audit Log Forwarding,omitempty"`
	ProvisioningErrorMessage string                   `yaml:"Provisioning Error Message,omitempty"`
	ProvisioningErrorCode    string                   `yaml:"Provisioning Error Code,omitempty"`
	LimitedSupport           []map[string]string      `yaml:"Limited Support,omitempty"`
	AuditLogRoleARN          string                   `yaml:"Audit Log Role ARN,omitempty"`
	FailedInflightChecks     string                   `yaml:"Failed Inflight Checks,omitempty"`
	ExternalAuthentication   string                   `yaml:"External Authentication,omitempty"`
	EnableDeleteProtection   string                   `yaml:"Delete Protection,omitempty"`
	EnableEtcdEncryption     string                   `yaml:"Etcd Encryption,omitempty"`
	EtcdKmsKeyARN            string                   `yaml:"Etcd KMS key ARN,omitempty"`
	RegistryConfiguration    []map[string]interface{} `yaml:"Registry Configuration,omitempty"`
	AutoNode                 AutoNodeDescription      `yaml:"AutoNode,omitempty"`
	ZeroEgress               string                   `yaml:"Zero Egress,omitempty"`
	SharedVPCConfig          []map[string]string      `yaml:"Shared VPC Config,omitempty"`
}

// Pasrse the result of 'rosa list cluster' to the ClusterList struct
func (c *clusterService) ReflectClusterList(result bytes.Buffer) (clusterList ClusterList, err error) {
	clusterList = ClusterList{}
	theMap := c.client.Parser.TableData.Input(result).Parse().Output()
	for _, cItem := range theMap {
		cluster := &ClusterListItem{}
		err = MapStructure(cItem, cluster)
		if err != nil {
			return
		}
		clusterList.Clusters = append(clusterList.Clusters, *cluster)
	}
	return clusterList, err
}

// Check the cluster with the id exists in the ClusterList
func (clusterList ClusterList) IsExist(clusterID string) (existed bool) {
	existed = false
	for _, c := range clusterList.Clusters {
		if c.ID == clusterID {
			existed = true
			break
		}
	}
	return
}

// Get specified cluster by cluster id
func (clusterList ClusterList) Cluster(clusterID string) (cluster ClusterListItem) {
	for _, c := range clusterList.Clusters {
		if c.ID == clusterID {
			return c
		}
	}
	return
}

// Get specified cluster by cluster name
func (clusterList ClusterList) ClusterByName(clusterName string) (cluster ClusterListItem) {
	for _, c := range clusterList.Clusters {
		if c.Name == clusterName {
			return c
		}
	}
	return
}

func (c *clusterService) DescribeCluster(clusterID string, flags ...string) (bytes.Buffer, error) {
	combflags := append([]string{"-c", clusterID}, flags...)
	describe := c.client.Runner.
		Cmd("describe", "cluster").
		CmdFlags(combflags...)
	return describe.Run()
}

func (c *clusterService) DescribeClusterAndReflect(clusterID string) (res *ClusterDescription, err error) {
	output, err := c.DescribeCluster(clusterID)
	if err != nil {
		return nil, err
	}
	return c.ReflectClusterDescription(output)
}

// Pasrse the result of 'rosa describe cluster' to the RosaClusterDescription struct
func (c *clusterService) ReflectClusterDescription(result bytes.Buffer) (res *ClusterDescription, err error) {
	var data []byte
	res = new(ClusterDescription)
	theMap, err := c.client.
		Parser.
		TextData.
		Input(result).
		Parse().
		TransformOutput(func(str string) (newStr string) {
			// Apply transformation to avoid issue with the list of Inflight checks below
			// It will consider
			newStr = strings.Replace(str, "Failed Inflight Checks:", "Failed Inflight Checks: |", 1)
			newStr = strings.ReplaceAll(newStr, "\t", "  ")
			newStr = strings.ReplaceAll(newStr, "not found: Role name", "not found:Role name")
			// Until https://issues.redhat.com/browse/OCM-11830 fixed
			newStr = strings.Replace(newStr, "Platform Allowlist:", "Platform Allowlist: \n    - ID:", 1)
			newStr = strings.Replace(newStr, "[DEPRECATED] User Workload Monitoring:", "User Workload Monitoring:", 1)
			return
		}).
		YamlToMap()
	if err != nil {
		return
	}
	data, err = yaml.Marshal(&theMap)
	if err != nil {
		return
	}
	err = yaml.Unmarshal(data, res)
	return res, err
}

func (c *clusterService) List() (bytes.Buffer, error) {
	list := c.client.Runner.Cmd("list", "cluster").CmdFlags()
	return list.Run()
}

func (c *clusterService) CreateDryRun(clusterName string, flags ...string) (bytes.Buffer, error) {
	combflags := append([]string{"-c", clusterName, "--dry-run", "--mode=auto", "--yes"}, flags...)
	return config.RetryOnAWSRegionsCredentialError(func() (bytes.Buffer, error) {
		createDryRun := c.client.Runner.
			Cmd("create", "cluster").
			CmdFlags(combflags...)
		return createDryRun.Run()
	}, 3, 10*time.Second)
}

func (c *clusterService) Create(clusterName string, flags ...string) (bytes.Buffer, string, error) {
	combflags := append([]string{"-c", clusterName}, flags...)
	createCommand := c.client.Runner.
		Cmd("create", "cluster").
		CmdFlags(combflags...)
	output, err := createCommand.Run()
	return output, createCommand.CMDString(), err
}

func (c *clusterService) DeleteCluster(clusterID string, flags ...string) (bytes.Buffer, error) {
	combflags := append([]string{"-c", clusterID}, flags...)
	deleteCluster := c.client.Runner.
		Cmd("delete", "cluster").
		CmdFlags(combflags...)
	return deleteCluster.Run()
}

func (c *clusterService) EditCluster(clusterID string, flags ...string) (bytes.Buffer, error) {
	combflags := append([]string{"-c", clusterID}, flags...)
	editCluster := c.client.Runner.
		Cmd("edit", "cluster").
		CmdFlags(combflags...)
	return editCluster.Run()
}

func (c *clusterService) InstallLog(clusterID string, flags ...string) (bytes.Buffer, error) {
	installLog := c.client.Runner.
		Cmd("logs", "install", "-c", clusterID).
		CmdFlags(flags...)
	return installLog.Run()
}

func (c *clusterService) UnInstallLog(clusterID string, flags ...string) (bytes.Buffer, error) {
	UnInstallLog := c.client.Runner.
		Cmd("logs", "uninstall", "-c", clusterID).
		CmdFlags(flags...)
	return UnInstallLog.Run()
}

func (c *clusterService) CleanResources(clusterID string) (errors []error) {
	log.Logger.Debugf("Nothing releated to cluster was done there")
	return
}

// Check if the cluster is hosted-cp cluster
func (c *clusterService) IsHostedCPCluster(clusterID string) (bool, error) {
	jsonData, err := c.GetJSONClusterDescription(clusterID)
	if err != nil {
		return false, err
	}
	return jsonData.DigBool("hypershift", "enabled"), nil
}

// Check if the cluster is sts cluster. hosted-cp cluster is also treated as sts cluster
func (c *clusterService) IsSTSCluster(clusterID string) (bool, error) {
	jsonData, err := c.GetJSONClusterDescription(clusterID)
	if err != nil {
		return false, err
	}
	return jsonData.DigBool("aws", "sts", "enabled"), nil
}

// Check if the cluster is private cluster
func (c *clusterService) IsPrivateCluster(clusterID string) (bool, error) {
	jsonData, err := c.GetJSONClusterDescription(clusterID)
	if err != nil {
		return false, err
	}
	return jsonData.DigString("api", "listening") == "internal", nil
}

// Check if the cluster is using reusable oidc-config
func (c *clusterService) IsUsingReusableOIDCConfig(clusterID string) (bool, error) {
	jsonData, err := c.GetJSONClusterDescription(clusterID)
	if err != nil {
		return false, err
	}
	return jsonData.DigBool("aws", "sts", "oidc_config", "reusable"), nil
}

// IsMultiArch Check if the cluster is multi arch
func (c *clusterService) IsMultiArch(clusterID string) (bool, error) {
	jsonData, err := c.GetJSONClusterDescription(clusterID)
	if err != nil {
		return false, err
	}
	return jsonData.DigBool("multi_arch_enabled"), nil
}

// Get cluster version
func (c *clusterService) GetClusterVersion(clusterID string) (clusterVersion config.Version, err error) {
	var clusterConfig *config.ClusterConfig
	clusterConfig, err = config.ParseClusterProfile()
	if err != nil {
		return
	}

	if clusterConfig.Version.RawID != "" {
		clusterVersion = *clusterConfig.Version
	} else {
		// Else retrieve from cluster description
		var jsonData *jsonData
		jsonData, err = c.GetJSONClusterDescription(clusterID)
		if err != nil {
			return
		}
		clusterVersion = config.Version{
			RawID:        jsonData.DigString("version", "raw_id"),
			ChannelGroup: jsonData.DigString("version", "channel_group"),
		}
	}
	return
}

func (c *clusterService) GetClusterName(clusterID string) (clusterName string, err error) {
	var clusterConfig *config.ClusterConfig
	clusterConfig, err = config.ParseClusterProfile()
	return clusterConfig.Name, err
}

func computeNextMinorChannel(channelGroup string, clusterVersion string) (string, error) {
	group := strings.TrimSpace(channelGroup)
	if group == "" {
		return "", fmt.Errorf("channel group is required to compute the next-minor channel")
	}

	major, minor, _, err := helper.ParseVersion(clusterVersion)
	if err != nil {
		return "", fmt.Errorf("failed to parse cluster version %q: %w", clusterVersion, err)
	}

	return fmt.Sprintf("%s-%d.%d", group, major, minor+1), nil
}

func prepareYStreamUpgradeChannel(
	clusterID string,
	currentChannel string,
	clusterVersion string,
	channelGroup string,
	editCluster func(clusterID string, flags ...string) (bytes.Buffer, error),
) (*YStreamUpgradePreparation, error) {
	preparation := &YStreamUpgradePreparation{
		ClusterVersion: clusterVersion,
		CurrentChannel: strings.TrimSpace(currentChannel),
	}

	desiredChannel, err := computeNextMinorChannel(channelGroup, clusterVersion)
	if err != nil {
		return nil, err
	}
	preparation.DesiredChannel = desiredChannel

	if preparation.CurrentChannel == desiredChannel {
		return preparation, nil
	}
	if editCluster == nil {
		return nil, fmt.Errorf("edit cluster function is required to set desired channel %q", desiredChannel)
	}

	if _, err := editCluster(clusterID, "--channel", desiredChannel, "-y"); err != nil {
		return nil, fmt.Errorf(
			"failed to update cluster %s channel from %q to %q: %w",
			clusterID,
			preparation.CurrentChannel,
			desiredChannel,
			err,
		)
	}

	preparation.CurrentChannel = desiredChannel
	return preparation, nil
}

func (c *clusterService) PrepareClusterForYStreamUpgrade(
	clusterID string,
	channelGroup string,
) (*YStreamUpgradePreparation, error) {
	jsonData, err := c.GetJSONClusterDescription(clusterID)
	if err != nil {
		return nil, err
	}

	clusterVersion := strings.TrimSpace(jsonData.DigString("version", "raw_id"))
	if clusterVersion == "" {
		return nil, fmt.Errorf("cluster %s returned an empty raw version while preparing y-stream upgrade", clusterID)
	}

	if strings.TrimSpace(channelGroup) == "" {
		channelGroup = jsonData.DigString("version", "channel_group")
		if strings.TrimSpace(channelGroup) == "" {
			return nil, fmt.Errorf(
				"cluster %s has no channel group in profile or cluster description",
				clusterID,
			)
		}
	}

	clusterDescription, err := c.DescribeClusterAndReflect(clusterID)
	if err != nil {
		return nil, err
	}

	return prepareYStreamUpgradeChannel(
		clusterID,
		clusterDescription.Channel,
		clusterVersion,
		channelGroup,
		c.EditCluster,
	)
}

func (c *clusterService) GetJSONClusterDescription(clusterID string) (*jsonData, error) {
	c.client.Runner.JsonFormat()
	defer c.client.Runner.UnsetFormat()
	output, err := c.DescribeCluster(clusterID)
	if err != nil {
		log.Logger.Errorf("it met error when describeCluster in IsUsingReusableOIDCConfig is %v", err)
		return nil, err
	}
	return c.client.Parser.JsonData.Input(output).Parse(), nil
}

// GetAdvertisedUpgradeTargets returns the cluster's current raw version and the
// upgrade targets advertised for it, both read from the cluster description.
// This is the source upgrade expectations are built from: it is the same data
// the upgrade commands render, but it is read through a different command, so
// asserting one against the other stays meaningful. An empty target list means
// the cluster is currently offered no upgrade, which callers assert on rather
// than skip.
func (c *clusterService) GetAdvertisedUpgradeTargets(clusterID string) (string, []string, error) {
	jsonData, err := c.GetJSONClusterDescription(clusterID)
	if err != nil {
		return "", nil, err
	}
	return advertisedUpgradeTargets(jsonData, clusterID)
}

// advertisedUpgradeTargets reads the current version and the advertised upgrade
// targets out of a parsed cluster description. The version comes from the live
// description rather than from the profile the cluster was created with, and the
// target list is always non-nil so that "no upgrade is advertised" is a value
// callers assert on.
func advertisedUpgradeTargets(clusterDescription *jsonData, clusterID string) (string, []string, error) {
	clusterVersion := strings.TrimSpace(clusterDescription.DigString("version", "raw_id"))
	if clusterVersion == "" {
		return "", nil, fmt.Errorf("cluster %s returned an empty raw version", clusterID)
	}

	targets := []string{}
	advertised := clusterDescription.DigObject("version", "available_upgrades")
	if advertised == nil {
		return clusterVersion, targets, nil
	}

	values, ok := advertised.([]interface{})
	if !ok {
		return "", nil, fmt.Errorf(
			"cluster %s returned available_upgrades of unexpected type %T",
			clusterID,
			advertised,
		)
	}

	for _, value := range values {
		target, ok := value.(string)
		if !ok {
			return "", nil, fmt.Errorf(
				"cluster %s advertised the upgrade target %v of unexpected type %T",
				clusterID,
				value,
				value,
			)
		}
		targets = append(targets, strings.TrimSpace(target))
	}
	return clusterVersion, targets, nil
}

// Check if the cluster is byo vpc cluster
func (c *clusterService) IsBYOVPCCluster(clusterID string) (bool, error) {
	jsonData, err := c.GetJSONClusterDescription(clusterID)
	if err != nil {
		return false, err
	}
	if len(jsonData.DigString("aws", "subnet_ids")) > 0 {
		return true, nil
	}
	return false, nil
}

func (c *clusterService) DetectProxy(clusterDescription *ClusterDescription) (string, string, string) {
	clusterHTTPProxy, clusterHTTPSProxy, clusterNoProxy := "", "", ""
	for _, itemMap := range clusterDescription.Proxy {
		if value, ok := itemMap["HTTPProxy"]; ok {
			clusterHTTPProxy = value
		}
		if value, ok := itemMap["HTTPSProxy"]; ok {
			clusterHTTPSProxy = value
		}
		if value, ok := itemMap["NoProxy"]; ok {
			clusterNoProxy = value
		}

	}
	return clusterHTTPProxy, clusterHTTPSProxy, clusterNoProxy
}

func RetrieveDesiredComputeNodes(clusterDescription *ClusterDescription) (nodesNb int, err error) {
	if clusterDescription.Nodes[0]["Compute (desired)"] != nil {
		var isInt bool
		nodesNb, isInt = clusterDescription.Nodes[0]["Compute (desired)"].(int)
		if !isInt {
			err = fmt.Errorf("'%v' is not an integer value", isInt)
		}
	} else {
		// Try autoscale one
		autoscaleInfo := clusterDescription.Nodes[0]["Compute (Autoscaled)"].(string)
		nodesNb, err = strconv.Atoi(strings.Split(autoscaleInfo, "-")[0])
	}
	return
}

// Check if the cluster is external authentication enabled cluster
func (c *clusterService) IsExternalAuthenticationEnabled(clusterID string) (bool, error) {
	jsonData, err := c.GetJSONClusterDescription(clusterID)
	if err != nil {
		return false, err
	}
	return jsonData.DigBool("external_auth_config", "enabled"), nil
}

func (c *clusterService) HibernateCluster(clusterID string, flags ...string) (bytes.Buffer, error) {
	combflags := append([]string{"-c", clusterID}, flags...)
	hibernate := c.client.Runner.
		Cmd("hibernate", "cluster").
		CmdFlags(combflags...)
	return hibernate.Run()
}

func (c *clusterService) ResumeCluster(clusterID string, flags ...string) (bytes.Buffer, error) {
	combflags := append([]string{"-c", clusterID}, flags...)
	resume := c.client.Runner.
		Cmd("resume", "cluster").
		CmdFlags(combflags...)
	return resume.Run()
}

// Wait cluster to some status, the inerval and duration are using minute
func (c *clusterService) WaitClusterStatus(clusterID string, status string, interval int, duration int) error {
	if strings.TrimSpace(clusterID) == "" {
		return fmt.Errorf("cluster ID is required when waiting for cluster status %s", status)
	}

	waitInterval := time.Duration(interval) * time.Minute
	if waitInterval <= 0 {
		waitInterval = time.Millisecond
	}
	waitTimeout := time.Duration(duration) * time.Minute
	if waitTimeout <= 0 {
		waitTimeout = 200 * time.Millisecond
	}

	if status == constants.Ready {
		return waitForClusterReadyStatus(
			clusterID,
			waitInterval,
			waitTimeout,
			func() (*ClusterDescription, error) {
				return c.DescribeClusterAndReflect(clusterID)
			},
		)
	}

	err := wait.PollUntilContextTimeout(
		context.Background(),
		waitInterval,
		waitTimeout,
		false,
		func(context.Context) (bool, error) {
			clusterListB, err := c.List()
			if err != nil {
				return false, err
			}
			clusterList, err := c.ReflectClusterList(clusterListB)
			if err != nil {
				return false, err
			}
			clusterItem := clusterList.Cluster(clusterID)
			if err != nil {
				return false, err
			}
			if clusterItem.State == status {
				return true, nil
			}
			return false, err
		})
	return err
}

func waitForClusterReadyStatus(
	clusterID string,
	interval time.Duration,
	timeout time.Duration,
	getDescription func() (*ClusterDescription, error),
) error {
	var lastDescription *ClusterDescription
	err := wait.PollUntilContextTimeout(
		context.Background(),
		interval,
		timeout,
		true,
		func(context.Context) (bool, error) {
			description, err := getDescription()
			if err != nil {
				if isClusterNotFoundErr(clusterID, err) {
					return false, fmt.Errorf(
						"cluster %s not found while waiting for it to become ready: %w",
						clusterID, err,
					)
				}
				return false, err
			}
			lastDescription = description

			return evaluateReadyClusterState(clusterID, description)
		},
	)
	if err == nil {
		return nil
	}

	if errors.Is(err, context.DeadlineExceeded) {
		return formatReadyClusterTimeout(clusterID, timeout, lastDescription)
	}

	return err
}

func isClusterNotFoundErr(clusterID string, err error) bool {
	if err == nil {
		return false
	}

	message := err.Error()
	return strings.Contains(message,
		fmt.Sprintf("There is no cluster with identifier or name '%s'", clusterID)) ||
		strings.Contains(message, fmt.Sprintf("Cluster '%s' not found", clusterID))
}

func provisioningDetails(description *ClusterDescription) []string {
	if description == nil {
		return nil
	}

	details := []string{}
	if description.ProvisioningErrorCode != "" {
		details = append(details, fmt.Sprintf("provisioning error code: %s", description.ProvisioningErrorCode))
	}
	if description.ProvisioningErrorMessage != "" {
		details = append(details, fmt.Sprintf("provisioning error message: %s", description.ProvisioningErrorMessage))
	}
	if description.FailedInflightChecks != "" {
		details = append(details, fmt.Sprintf("failed inflight checks: %s", description.FailedInflightChecks))
	}

	return details
}

func formatReadyClusterError(clusterID string, description *ClusterDescription) error {
	details := provisioningDetails(description)
	if len(details) == 0 {
		return fmt.Errorf("cluster %s is in %s state", clusterID, description.State)
	}

	return fmt.Errorf("cluster %s is in %s state (%s)",
		clusterID, description.State, strings.Join(details, "; "))
}

func formatReadyClusterTimeout(clusterID string, timeout time.Duration, description *ClusterDescription) error {
	timeoutMinutes := int(timeout / time.Minute)
	if description == nil {
		return fmt.Errorf("timeout for cluster ready waiting after %d mins", timeoutMinutes)
	}

	details := append([]string{fmt.Sprintf("last state: %s", description.State)}, provisioningDetails(description)...)

	return fmt.Errorf("timeout for cluster ready waiting after %d mins (%s)",
		timeoutMinutes, strings.Join(details, "; "))
}

func evaluateReadyClusterState(clusterID string, description *ClusterDescription) (bool, error) {
	if description == nil {
		return false, fmt.Errorf("no cluster description found for %s", clusterID)
	}

	if description.State == constants.Ready {
		return true, nil
	}

	if strings.Contains(description.State, constants.Uninstalling) {
		return false, fmt.Errorf("cluster %s is %s now. Cannot wait for it ready",
			clusterID, constants.Uninstalling)
	}

	if strings.Contains(description.State, constants.Error) {
		return false, formatReadyClusterError(clusterID, description)
	}

	if strings.TrimSpace(description.State) == "" {
		return false, fmt.Errorf("cluster %s returned an empty state", clusterID)
	}

	// Detect STS assume-role failures in "waiting" state — fail fast instead of polling to timeout
	if strings.Contains(description.State, "waiting") &&
		strings.Contains(description.State, "Failed to assume") {
		return false, fmt.Errorf(
			"cluster %s has an STS assume-role failure that won't self-resolve: %s",
			clusterID, description.State)
	}

	return false, nil
}

// waitForClusterUpgradeCompleted polls getDescription until the cluster reports
// targetVersion and the ready state. A scheduled upgrade only proves the policy
// was accepted, so both conditions are required before an upgrade counts as one
// the cluster actually completed.
//
// A failed read does not end the wait: a single transient command failure should
// not discard an upgrade that is still progressing, so the failure is logged,
// kept, and reported if the wait times out. A cluster that can no longer finish
// the upgrade does end it, so a long budget is not spent on a cluster that is
// gone or has stopped in a state evaluateReadyClusterState rejects; the wait
// then reports that diagnosis instead of a timeout.
//
// The timeout names the expected target next to the last version and state
// observed, so a cluster that did not finish inside the budget can be told apart
// from one that stopped on another version or never returned to ready.
func waitForClusterUpgradeCompleted(
	clusterID string,
	targetVersion string,
	waitInterval time.Duration,
	waitTimeout time.Duration,
	getDescription func() (*ClusterDescription, error),
) error {
	clusterID = strings.TrimSpace(clusterID)
	if clusterID == "" {
		return fmt.Errorf("cluster ID is required when waiting for an upgrade to complete")
	}

	targetVersion = strings.TrimSpace(targetVersion)
	if targetVersion == "" {
		return fmt.Errorf(
			"target version is required when waiting for the upgrade of cluster %s to complete",
			clusterID,
		)
	}

	lastVersion := unknownUpgradeObservation
	lastState := unknownUpgradeObservation
	var lastErr error
	var terminalErr error

	effectiveTimeout, pollErr := pollUntilDone(
		waitInterval,
		waitTimeout,
		defaultUpgradeCompletionPollInterval,
		defaultUpgradeCompletionPollTimeout,
		func() bool {
			description, err := getDescription()
			if err != nil {
				if isClusterNotFoundErr(clusterID, err) {
					terminalErr = fmt.Errorf(
						"cluster %s not found while waiting for its upgrade to complete: %w",
						clusterID, err,
					)
					return true
				}
				lastErr = err
				log.Logger.Warnf(
					"Failed to describe cluster %s while waiting for its upgrade to complete: %v",
					clusterID, err)
				return false
			}

			lastErr = nil
			if description == nil {
				terminalErr = fmt.Errorf("no cluster description found for %s", clusterID)
				return true
			}

			// The version and state are compared trimmed, so padding in the
			// command output cannot silently hold the wait open. The state is
			// read from a copy so that evaluateReadyClusterState sees the same
			// trimmed value this function compares.
			observed := *description
			observed.OpenshiftVersion = strings.TrimSpace(observed.OpenshiftVersion)
			observed.State = strings.TrimSpace(observed.State)
			lastVersion, lastState = observed.OpenshiftVersion, observed.State

			ready, stateErr := evaluateReadyClusterState(clusterID, &observed)
			if stateErr != nil {
				terminalErr = stateErr
				return true
			}

			return ready && lastVersion == targetVersion
		},
	)

	if terminalErr != nil {
		return fmt.Errorf(
			"cluster %s cannot complete its upgrade to %s: %w",
			clusterID,
			targetVersion,
			terminalErr,
		)
	}

	if pollErr == nil {
		return nil
	}

	timeoutErr := fmt.Errorf(
		"timeout after %s waiting for cluster %s to complete its upgrade to %s "+
			"(last observed version %q in state %q): %w",
		effectiveTimeout,
		clusterID,
		targetVersion,
		lastVersion,
		lastState,
		pollErr,
	)
	if lastErr != nil {
		return fmt.Errorf("%w: last error: %w", timeoutErr, lastErr)
	}

	return timeoutErr
}

func (c *clusterService) WaitForClusterUpgradeCompleted(
	clusterID string,
	targetVersion string,
	waitInterval time.Duration,
	waitTimeout time.Duration,
) error {
	clusterID = strings.TrimSpace(clusterID)
	return waitForClusterUpgradeCompleted(
		clusterID,
		targetVersion,
		waitInterval,
		waitTimeout,
		func() (*ClusterDescription, error) {
			return c.DescribeClusterAndReflect(clusterID)
		},
	)
}

// Wait for cluster deleted
func (c *clusterService) WaitClusterDeleted(clusterID string, interval int, duration int) error {
	err := wait.PollUntilContextTimeout(
		context.Background(),
		time.Duration(interval)*time.Minute,
		time.Duration(duration)*time.Minute,
		false,
		func(context.Context) (bool, error) {
			clusterListB, err := c.List()
			if err != nil {
				return false, err
			}
			clusterList, err := c.ReflectClusterList(clusterListB)
			if err != nil {
				return false, err
			}
			return !clusterList.IsExist(clusterID), err
		})
	return err
}

func (c *clusterService) WaitForClusterPassUninstalled(clusterID string, interval int, timeoutMin int) error {
	endTime := time.Now().Add(time.Duration(timeoutMin) * time.Minute)
	for time.Now().Before(endTime) {
		output, err := c.DescribeCluster(clusterID)
		if err != nil {
			if strings.Contains(output.String(),
				fmt.Sprintf("There is no cluster with identifier or name '%s'", clusterID)) ||
				strings.Contains(output.String(),
					fmt.Sprintf("Cluster '%s' not found", clusterID)) {
				log.Logger.Infof("Cluster %s has been deleted.", clusterID)
				return nil
			}
			log.Logger.Warnf("Issue retrieving cluster: %v.", err)
			continue
		}
		desc, err := c.ReflectClusterDescription(output)
		if err != nil {
			return err
		}
		if strings.Contains(desc.State, constants.Uninstalling) {
			time.Sleep(time.Duration(interval))
			continue
		}
		return fmt.Errorf("cluster %s is in status of %s which won't be deleted, stop waiting", clusterID, desc.State)
	}
	return fmt.Errorf("timeout for waiting for cluster deletion finished after %d mins", timeoutMin)
}

func (c *clusterService) WaitForClusterPassWaiting(clusterID string, interval int, timeoutMin int) error {
	endTime := time.Now().Add(time.Duration(timeoutMin) * time.Minute)
	for time.Now().Before(endTime) {
		clusterJsonData, err := c.GetJSONClusterDescription(clusterID)
		if err != nil {
			return err
		}
		if clusterJsonData.DigString("state") != constants.Waiting {
			log.Logger.Infof("Cluster %s is not in waiting state anymore", clusterID)
			return nil
		}
		time.Sleep(time.Duration(interval) * time.Minute)
	}
	return fmt.Errorf("timeout for cluster stuck waiting after %d mins", timeoutMin)
}

func (c *clusterService) IsLimitedSupport(clusterID string) (bool, error) {
	description, err := c.DescribeClusterAndReflect(clusterID)
	if err != nil {
		return false, err
	}
	limitedSupport := len(description.LimitedSupport) != 0
	return limitedSupport, nil
}
