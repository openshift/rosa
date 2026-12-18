// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package cluster

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"go.uber.org/mock/gomock"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	ec2svc "github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	v1alpha1 "github.com/openshift-online/rosa-seaplane-api/api/v1alpha1/public"
	seaplanescheme "github.com/openshift-online/rosa-seaplane-api/clientset/generated/scheme"
	"github.com/openshift-online/rosa-seaplane-api/clientset/platform"
	"github.com/spf13/cobra"

	pkgaws "github.com/openshift/rosa/pkg/aws"
	"github.com/openshift/rosa/pkg/clusterregistryconfig"
	"github.com/openshift/rosa/pkg/interactive"
	"github.com/openshift/rosa/pkg/rosa"
	seaplanemocks "github.com/openshift/rosa/pkg/seaplane/mocks"
	seaplanepathbind "github.com/openshift/rosa/pkg/seaplane/pathbind"
	"github.com/openshift/rosa/pkg/test"
)

var _ = Describe("seaplane dispatch", func() {
	var (
		origEnabled    func() bool
		origRunCluster func(*cobra.Command)
	)

	BeforeEach(func() {
		origEnabled = seaplaneEnabled
		origRunCluster = seaplaneCreateCluster
	})

	AfterEach(func() {
		seaplaneEnabled = origEnabled
		seaplaneCreateCluster = origRunCluster
	})

	It("routes to seaplaneCreateCluster when seaplane is enabled", func() {
		called := false
		seaplaneEnabled = func() bool { return true }
		seaplaneCreateCluster = func(*cobra.Command) { called = true }

		dispatch(nil, nil)

		Expect(called).To(BeTrue())
	})
})

var _ = Describe("validateSeaplaneNetwork", func() {
	DescribeTable("rejects invalid network options before creating a cluster",
		func(machine, service, pod string, multiAZ bool, hostPrefix int, expectedError string) {
			cidr := func(value string) net.IPNet {
				if value == "" {
					return net.IPNet{}
				}
				return *mustParseCIDR(value)
			}

			err := validateSeaplaneNetwork(cidr(machine), cidr(service), cidr(pod), multiAZ, hostPrefix)
			if expectedError == "" {
				Expect(err).NotTo(HaveOccurred())
			} else {
				Expect(err).To(MatchError(expectedError))
			}
		},
		Entry("detects overlapping service and pod ranges", "", "1.0.0.0/16", "1.0.0.0/16", false, 0,
			"Service CIDR '1.0.0.0/16' and pod CIDR '1.0.0.0/16' overlap"),
		Entry("rejects an oversized machine range", "2.0.0.0/8", "", "", false, 0,
			"The allowed block size must be between a /16 netmask and /25"),
		Entry("rejects a small service range", "", "1.0.0.0/25", "", false, 0,
			"Service CIDR value range is too small for correct provisioning."),
		Entry("rejects a small pod range", "", "", "1.0.0.0/28", false, 0,
			"Pod CIDR value range is too small for correct provisioning"),
		Entry("requires a larger machine range for multi-AZ", "2.0.0.0/25", "", "", true, 0,
			"The allowed block size must be between a /16 netmask and /24"),
		Entry("rejects an invalid host prefix", "2.0.0.0/25", "", "", false, 28,
			"invalid Network Host Prefix /28: Subnet length should be between 23 and 26"),
		Entry("accepts a valid HCP network", "10.0.0.0/16", "172.30.0.0/24", "10.128.0.0/14", false, 23, ""),
	)
})

var _ = Describe("rejectUnsupportedSeaplaneCreateFlags", func() {
	DescribeTable("checks effective values of explicitly set flags", func(name, value string, boolean, reject bool) {
		cmd := &cobra.Command{}
		if boolean {
			cmd.Flags().Bool(name, name == "sts", "")
		} else {
			cmd.Flags().String(name, "", "")
		}
		Expect(cmd.Flags().Set(name, value)).To(Succeed())
		err := rejectUnsupportedSeaplaneCreateFlags(cmd)
		if reject {
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("--" + name))
		} else {
			Expect(err).NotTo(HaveOccurred())
		}
	},
		Entry("classic boolean enabled", "non-sts", "true", true, true),
		Entry("classic boolean disabled", "non-sts", "false", true, false),
		Entry("STS disabled", "sts", "false", true, true),
		Entry("STS enabled", "sts", "true", true, false),
		Entry("classic string supplied", "controlplane-iam-role-arn", "arn:aws:iam::123456789012:role/control-plane", false, true),
		Entry("classic string unchanged", "controlplane-iam-role-arn", "", false, false),
	)

	It("rejects all explicitly set classic-only flags", func() {
		cmd := &cobra.Command{}
		var disableUWM bool
		var controlPlaneRoleARN string
		cmd.Flags().BoolVar(&disableUWM, "disable-workload-monitoring", false, "")
		cmd.Flags().StringVar(&controlPlaneRoleARN, "controlplane-iam-role-arn", "", "")
		Expect(cmd.Flags().Set("disable-workload-monitoring", "true")).To(Succeed())
		Expect(cmd.Flags().Set(
			"controlplane-iam-role-arn", "arn:aws:iam::123456789012:role/control-plane",
		)).To(Succeed())

		err := rejectUnsupportedSeaplaneCreateFlags(cmd)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("not supported for Seaplane cluster creation"))
		Expect(err.Error()).To(ContainSubstring("--disable-workload-monitoring"))
		Expect(err.Error()).To(ContainSubstring("--controlplane-iam-role-arn"))
	})

	It("allows create when classic-only flags are unset", func() {
		cmd := &cobra.Command{}
		var disableUWM bool
		cmd.Flags().BoolVar(&disableUWM, "disable-workload-monitoring", false, "")
		cmd.Flags().String("controlplane-iam-role-arn", "", "")

		Expect(rejectUnsupportedSeaplaneCreateFlags(cmd)).To(Succeed())
	})

	It("allows nil command", func() {
		Expect(rejectUnsupportedSeaplaneCreateFlags(nil)).To(Succeed())
	})
})

var _ = Describe("runSeaplane", func() {
	var (
		origExitFn          func(int)
		origDescribeSubnets func(context.Context, awssdk.Config, string) (*ec2svc.DescribeSubnetsOutput, error)
		origClusterInput    seaplanepathbind.ClusterCreateInput
		origArgs            struct {
			clusterName                 string
			operatorRolesPrefix         string
			subnetIDs                   []string
			machineCIDR                 net.IPNet
			serviceCIDR                 net.IPNet
			podCIDR                     net.IPNet
			multiAZ                     bool
			hostPrefix                  int
			networkType                 string
			noCni                       bool
			channel                     string
			version                     string
			tags                        []string
			properties                  []string
			dryRun                      bool
			additionalAllowedPrincipals []string
			spotTerminationURL          string
		}
		exited bool
		t      *test.TestingRuntime
	)

	BeforeEach(func() {
		origExitFn = seaplaneExitFn
		origDescribeSubnets = seaplaneDescribeSubnets
		origClusterInput = seaplaneClusterInput
		// These tests call the runner without Cobra, so no flag normalization runs.
		// Start with absent inputs instead of pointers allocated by flag registration.
		seaplaneClusterInput = seaplanepathbind.ClusterCreateInput{}
		origArgs.clusterName = args.clusterName
		origArgs.operatorRolesPrefix = args.operatorRolesPrefix
		origArgs.subnetIDs = args.subnetIDs
		origArgs.machineCIDR = args.machineCIDR
		origArgs.serviceCIDR = args.serviceCIDR
		origArgs.podCIDR = args.podCIDR
		origArgs.multiAZ = args.multiAZ
		origArgs.hostPrefix = args.hostPrefix
		origArgs.networkType = args.networkType
		origArgs.noCni = args.noCni
		origArgs.version = args.version
		origArgs.channel = args.channel
		origArgs.tags = args.tags
		origArgs.properties = args.properties
		origArgs.dryRun = args.dryRun
		origArgs.additionalAllowedPrincipals = args.additionalAllowedPrincipals
		origArgs.spotTerminationURL = args.spotTerminationQueueUrl

		exited = false
		seaplaneExitFn = func(int) { exited = true }

		args.clusterName = "test-cluster"
		args.operatorRolesPrefix = "test-cluster"
		args.subnetIDs = []string{"subnet-abc123"}
		args.machineCIDR = net.IPNet{}
		args.serviceCIDR = net.IPNet{}
		args.podCIDR = net.IPNet{}
		args.multiAZ = false
		args.hostPrefix = 0
		args.networkType = ""
		args.noCni = false
		args.channel = ""
		args.version = "quay.io/openshift-release-dev/ocp-release:5.0.0-rc.5-multi"
		args.tags = nil
		args.properties = nil
		args.dryRun = false
		seaplaneClusterInput.Tags = ""
		seaplaneClusterInput.Properties = ""
		args.additionalAllowedPrincipals = nil
		args.spotTerminationQueueUrl = ""

		t = test.NewTestRuntime()
		t.RosaRuntime.Creator = &pkgaws.Creator{
			AccountID: "123456789012",
			ARN:       "arn:aws-us-gov:iam::123456789012:user/test",
			Partition: "aws-us-gov",
		}
	})

	AfterEach(func() {
		seaplaneExitFn = origExitFn
		seaplaneDescribeSubnets = origDescribeSubnets
		seaplaneClusterInput = origClusterInput
		args.clusterName = origArgs.clusterName
		args.operatorRolesPrefix = origArgs.operatorRolesPrefix
		args.subnetIDs = origArgs.subnetIDs
		args.machineCIDR = origArgs.machineCIDR
		args.serviceCIDR = origArgs.serviceCIDR
		args.podCIDR = origArgs.podCIDR
		args.multiAZ = origArgs.multiAZ
		args.hostPrefix = origArgs.hostPrefix
		args.networkType = origArgs.networkType
		args.noCni = origArgs.noCni
		args.version = origArgs.version
		args.channel = origArgs.channel
		args.tags = origArgs.tags
		args.properties = origArgs.properties
		args.dryRun = origArgs.dryRun
		args.additionalAllowedPrincipals = origArgs.additionalAllowedPrincipals
		args.spotTerminationQueueUrl = origArgs.spotTerminationURL
	})

	It("maps the spot termination queue URL to the platform field", func() {
		args.clusterName = ""
		args.spotTerminationQueueUrl = "https://sqs.us-gov-east-1.amazonaws.com/123456789012/rosa-spot-queue"

		handler := &seaplaneClusterCreate{}
		input := &seaplanepathbind.ClusterCreateInput{}

		err := handler.PreRequest(context.Background(), t.RosaRuntime, input)

		Expect(err).To(MatchError(ContainSubstring("--cluster-name is required")))
		Expect(input.TerminationHandlerQueueURL).To(Equal(args.spotTerminationQueueUrl))
	})

	It("rejects an invalid spot termination queue URL before creating a cluster", func() {
		args.spotTerminationQueueUrl = "http://sqs.us-gov-east-1.amazonaws.com/123456789012/rosa-spot-queue"

		handler := &seaplaneClusterCreate{}

		err := handler.PreRequest(context.Background(), t.RosaRuntime, &seaplanepathbind.ClusterCreateInput{})

		Expect(err).To(MatchError(ContainSubstring("invalid value for '--spot-termination-queue-url'")))
	})

	stubSubnets := func(vpcID, az string) {
		seaplaneDescribeSubnets = func(_ context.Context, _ awssdk.Config, _ string) (*ec2svc.DescribeSubnetsOutput, error) {
			return &ec2svc.DescribeSubnetsOutput{
				Subnets: []ec2types.Subnet{
					{
						VpcId:            awssdk.String(vpcID),
						AvailabilityZone: awssdk.String(az),
						SubnetId:         awssdk.String("subnet-abc123"),
						CidrBlock:        awssdk.String("10.0.0.0/24"),
					},
				},
			}, nil
		}
	}

	It("creates a cluster and uses the partition in role ARNs", func() {
		ctrl := gomock.NewController(GinkgoT())
		seaplaneClient := seaplanemocks.NewMockInterface(ctrl)
		v1 := seaplanemocks.NewMockV1alpha1PublicInterface(ctrl)
		clusters := seaplanemocks.NewMockClusterInterface(ctrl)
		seaplaneClient.EXPECT().SeaplaneV1alpha1().Return(v1).AnyTimes()
		v1.EXPECT().Clusters().Return(clusters).AnyTimes()

		var capturedCluster *v1alpha1.Cluster
		clusters.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any()).
			DoAndReturn(func(_ context.Context, c *v1alpha1.Cluster, _ interface{}) (*v1alpha1.Cluster, error) {
				capturedCluster = c
				return &v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{UID: types.UID("cluster-uid")}}, nil
			})

		stubSubnets("vpc-123", "us-gov-east-1a")
		t.RosaRuntime.SeaplaneClient = seaplaneClient

		runSeaplane(t.RosaRuntime)

		Expect(exited).To(BeFalse())
		Expect(capturedCluster).NotTo(BeNil())
		Expect(capturedCluster.Spec.HostedCluster.Release.Image).To(Equal(args.version))
		rolesRef := capturedCluster.Spec.HostedCluster.Platform.AWS.RolesRef
		Expect(rolesRef.IngressARN).To(HavePrefix("arn:aws-us-gov:iam::"),
			"role ARNs must use the GovCloud partition")
		Expect(rolesRef.NodePoolManagementARN).To(HavePrefix("arn:aws-us-gov:iam::"),
			"role ARNs must use the GovCloud partition")
	})

	It("bridges existing registry flags into the typed cluster create request", func() {
		ctrl := gomock.NewController(GinkgoT())
		client := seaplanemocks.NewMockInterface(ctrl)
		v1 := seaplanemocks.NewMockV1alpha1PublicInterface(ctrl)
		clusters := seaplanemocks.NewMockClusterInterface(ctrl)
		client.EXPECT().SeaplaneV1alpha1().Return(v1)
		v1.EXPECT().Clusters().Return(clusters)
		clusters.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, cluster *v1alpha1.Cluster, _ platform.CreateOptions) (*v1alpha1.Cluster, error) {
				Expect(cluster.Spec.HostedCluster.Configuration).NotTo(BeNil())
				image := cluster.Spec.HostedCluster.Configuration.Image
				Expect(image).NotTo(BeNil())
				Expect(image.RegistrySources.BlockedRegistries).To(Equal([]string{"blocked.example.com"}))
				Expect(image.RegistrySources.InsecureRegistries).To(Equal([]string{"internal.example.com:5000"}))
				Expect(image.RegistrySources.AllowedRegistries).To(BeEmpty())
				Expect(image.AllowedRegistriesForImport).To(Equal([]v1alpha1.RegistryLocation{
					{DomainName: "internal.example.com:5000", Insecure: true},
				}))
				Expect(cluster.Spec.RegistryAdditionalTrustedCA).To(Equal(map[string]string{
					"internal.example.com:5000": "test certificate",
				}))
				return cluster, nil
			})
		cmd := &cobra.Command{}
		previousRegistryArgs := clusterRegistryConfigArgs
		DeferCleanup(func() { clusterRegistryConfigArgs = previousRegistryArgs })
		clusterRegistryConfigArgs = clusterregistryconfig.AddClusterRegistryConfigFlags(cmd)
		file := filepath.Join(GinkgoT().TempDir(), "registry-ca.json")
		Expect(os.WriteFile(file, []byte(`{"internal.example.com:5000":"test certificate"}`), 0600)).To(Succeed())
		for name, value := range map[string]string{
			"registry-config-blocked-registries":            "blocked.example.com",
			"registry-config-insecure-registries":           "internal.example.com:5000",
			"registry-config-allowed-registries-for-import": "internal.example.com:5000:true",
			"registry-config-additional-trusted-ca":         file,
		} {
			Expect(cmd.Flags().Set(name, value)).To(Succeed())
		}
		stubSubnets("vpc-123", "us-gov-east-1a")
		t.RosaRuntime.SeaplaneClient = client
		Expect(runSeaplaneCreate(context.Background(), t.RosaRuntime, cmd)).To(Succeed())
	})

	It("rejects the OCM registry allowlist before doing create preflight lookups", func() {
		cmd := &cobra.Command{}
		previousRegistryArgs := clusterRegistryConfigArgs
		DeferCleanup(func() { clusterRegistryConfigArgs = previousRegistryArgs })
		clusterRegistryConfigArgs = clusterregistryconfig.AddClusterRegistryConfigFlags(cmd)
		Expect(cmd.Flags().Set("registry-config-platform-allowlist", "allowlist-id")).To(Succeed())
		handler := &seaplaneClusterCreate{cmd: cmd}
		Expect(handler.PreRequest(context.Background(), t.RosaRuntime, &seaplaneClusterInput)).To(
			MatchError(ContainSubstring("not supported for Platform API clusters")))
	})

	It("does not submit a Platform API create request for a dry run", func() {
		args.dryRun = true
		stubSubnets("vpc-123", "us-gov-east-1a")

		err := runSeaplaneCreate(context.Background(), t.RosaRuntime, nil)

		Expect(err).NotTo(HaveOccurred())
	})

	It("rejects a machine CIDR that does not contain the selected subnet in dry-run mode", func() {
		args.dryRun = true
		args.machineCIDR = *mustParseCIDR("192.168.1.0/23")
		stubSubnets("vpc-123", "us-gov-east-1a")

		err := runSeaplaneCreate(context.Background(), t.RosaRuntime, nil)

		Expect(err).To(MatchError(
			"All Hosted Control Plane clusters need a pre-configured VPC. Please check: " + createVpcForHcpDoc,
		))
	})

	It("validates network errors before requiring Platform API create inputs in dry-run mode", func() {
		args.dryRun = true
		args.serviceCIDR = *mustParseCIDR("1.0.0.0/16")
		args.podCIDR = *mustParseCIDR("1.0.0.0/16")

		err := runSeaplaneCreate(context.Background(), t.RosaRuntime, nil)

		Expect(err).To(MatchError("Service CIDR '1.0.0.0/16' and pod CIDR '1.0.0.0/16' overlap"))
	})

	It("maps additional allowed principals to the Platform API array", func() {
		args.additionalAllowedPrincipals = []string{
			"arn:aws:iam::123456789012:role/one",
			"arn:aws:iam::123456789012:role/two",
		}

		ctrl := gomock.NewController(GinkgoT())
		seaplaneClient := seaplanemocks.NewMockInterface(ctrl)
		v1 := seaplanemocks.NewMockV1alpha1PublicInterface(ctrl)
		clusters := seaplanemocks.NewMockClusterInterface(ctrl)
		seaplaneClient.EXPECT().SeaplaneV1alpha1().Return(v1).AnyTimes()
		v1.EXPECT().Clusters().Return(clusters).AnyTimes()

		var capturedCluster *v1alpha1.Cluster
		clusters.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any()).
			DoAndReturn(func(_ context.Context, c *v1alpha1.Cluster, _ interface{}) (*v1alpha1.Cluster, error) {
				capturedCluster = c
				return &v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{UID: types.UID("cluster-uid")}}, nil
			})

		stubSubnets("vpc-123", "us-gov-east-1a")
		t.RosaRuntime.SeaplaneClient = seaplaneClient

		runSeaplane(t.RosaRuntime)

		Expect(exited).To(BeFalse())
		Expect(capturedCluster).NotTo(BeNil())
		Expect(capturedCluster.Spec.HostedCluster.Platform.AWS.AdditionalAllowedPrincipals).To(Equal([]string{
			"arn:aws:iam::123456789012:role/one",
			"arn:aws:iam::123456789012:role/two",
		}))
	})

	It("rejects invalid additional allowed principals before creating a cluster", func() {
		args.additionalAllowedPrincipals = []string{"zzzz"}

		err := setAdditionalAllowedPrincipals(&seaplanepathbind.ClusterCreateInput{})

		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("Expected valid ARNs for additional allowed principals list"))
	})

	It("resolves an OIDC config name to its UID for the cluster spec", func() {
		originalArgs := args
		originalInput := seaplaneClusterInput
		DeferCleanup(func() {
			args = originalArgs
			seaplaneClusterInput = originalInput
		})
		args.oidcConfigId = "managed-config"
		seaplaneClusterInput.OidcConfigId = ""

		ctrl := gomock.NewController(GinkgoT())
		seaplaneClient := seaplanemocks.NewMockInterface(ctrl)
		v1 := seaplanemocks.NewMockV1alpha1PublicInterface(ctrl)
		clusters := seaplanemocks.NewMockClusterInterface(ctrl)
		oidcConfigs := seaplanemocks.NewMockOidcConfigInterface(ctrl)
		seaplaneClient.EXPECT().SeaplaneV1alpha1().Return(v1).AnyTimes()
		v1.EXPECT().Clusters().Return(clusters).AnyTimes()
		v1.EXPECT().OidcConfigs().Return(oidcConfigs).AnyTimes()
		oidcConfigs.EXPECT().List(gomock.Any(), platform.ListOptions{}).Return(
			&v1alpha1.OidcConfigList{Items: []v1alpha1.OidcConfig{{
				ObjectMeta: metav1.ObjectMeta{Name: "managed-config", UID: types.UID("oidc-config-uid")},
			}}}, nil)

		var capturedCluster *v1alpha1.Cluster
		clusters.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any()).
			DoAndReturn(func(_ context.Context, c *v1alpha1.Cluster, _ interface{}) (*v1alpha1.Cluster, error) {
				capturedCluster = c
				return &v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{UID: types.UID("cluster-uid")}}, nil
			})

		stubSubnets("vpc-123", "us-gov-east-1a")
		t.RosaRuntime.SeaplaneClient = seaplaneClient
		runSeaplane(t.RosaRuntime)

		Expect(exited).To(BeFalse())
		Expect(capturedCluster).NotTo(BeNil())
		Expect(capturedCluster.Spec.OidcConfigID).To(Equal("oidc-config-uid"))
	})

	It("sends user defined AWS tags as spec.tags", func() {
		ctrl := gomock.NewController(GinkgoT())
		seaplaneClient := seaplanemocks.NewMockInterface(ctrl)
		v1 := seaplanemocks.NewMockV1alpha1PublicInterface(ctrl)
		clusters := seaplanemocks.NewMockClusterInterface(ctrl)
		seaplaneClient.EXPECT().SeaplaneV1alpha1().Return(v1).AnyTimes()
		v1.EXPECT().Clusters().Return(clusters).AnyTimes()

		var capturedCluster *v1alpha1.Cluster
		clusters.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any()).
			DoAndReturn(func(_ context.Context, c *v1alpha1.Cluster, _ interface{}) (*v1alpha1.Cluster, error) {
				capturedCluster = c
				return &v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{UID: types.UID("cluster-uid")}}, nil
			})

		args.tags = []string{"cost-center:eng", "owner:platform"}
		stubSubnets("vpc-123", "us-gov-east-1a")
		t.RosaRuntime.SeaplaneClient = seaplaneClient

		runSeaplane(t.RosaRuntime)

		Expect(exited).To(BeFalse())
		Expect(capturedCluster).NotTo(BeNil())
		Expect(capturedCluster.Spec.Tags).To(Equal(map[string]string{
			"cost-center": "eng",
			"owner":       "platform",
		}))
	})

	It("sends user defined properties as spec.properties", func() {
		ctrl := gomock.NewController(GinkgoT())
		seaplaneClient := seaplanemocks.NewMockInterface(ctrl)
		v1 := seaplanemocks.NewMockV1alpha1PublicInterface(ctrl)
		clusters := seaplanemocks.NewMockClusterInterface(ctrl)
		seaplaneClient.EXPECT().SeaplaneV1alpha1().Return(v1).AnyTimes()
		v1.EXPECT().Clusters().Return(clusters).AnyTimes()

		var capturedCluster *v1alpha1.Cluster
		clusters.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any()).
			DoAndReturn(func(_ context.Context, c *v1alpha1.Cluster, _ interface{}) (*v1alpha1.Cluster, error) {
				capturedCluster = c
				return &v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{UID: types.UID("cluster-uid")}}, nil
			})

		args.properties = []string{"zero_egress:true", "team:core", "flag"}
		stubSubnets("vpc-123", "us-gov-east-1a")
		t.RosaRuntime.SeaplaneClient = seaplaneClient

		runSeaplane(t.RosaRuntime)

		Expect(exited).To(BeFalse())
		Expect(capturedCluster).NotTo(BeNil())
		Expect(capturedCluster.Spec.Properties).To(Equal(map[string]string{
			"zero_egress": "true",
			"team":        "core",
			"flag":        "true",
		}))
	})

	It("rejects empty property entries before creating a cluster", func() {
		args.properties = []string{""}

		err := runSeaplaneCreate(context.Background(), t.RosaRuntime, nil)

		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("invalid property"))
	})

	It("leaves spec.properties unset when no properties are supplied", func() {
		ctrl := gomock.NewController(GinkgoT())
		seaplaneClient := seaplanemocks.NewMockInterface(ctrl)
		v1 := seaplanemocks.NewMockV1alpha1PublicInterface(ctrl)
		clusters := seaplanemocks.NewMockClusterInterface(ctrl)
		seaplaneClient.EXPECT().SeaplaneV1alpha1().Return(v1).AnyTimes()
		v1.EXPECT().Clusters().Return(clusters).AnyTimes()

		var capturedCluster *v1alpha1.Cluster
		clusters.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any()).
			DoAndReturn(func(_ context.Context, c *v1alpha1.Cluster, _ interface{}) (*v1alpha1.Cluster, error) {
				capturedCluster = c
				return &v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{UID: types.UID("cluster-uid")}}, nil
			})

		stubSubnets("vpc-123", "us-gov-east-1a")
		t.RosaRuntime.SeaplaneClient = seaplaneClient

		runSeaplane(t.RosaRuntime)

		Expect(exited).To(BeFalse())
		Expect(capturedCluster).NotTo(BeNil())
		Expect(capturedCluster.Spec.Properties).To(BeEmpty())
	})

	It("leaves spec.tags unset when no tags are supplied", func() {
		ctrl := gomock.NewController(GinkgoT())
		seaplaneClient := seaplanemocks.NewMockInterface(ctrl)
		v1 := seaplanemocks.NewMockV1alpha1PublicInterface(ctrl)
		clusters := seaplanemocks.NewMockClusterInterface(ctrl)
		seaplaneClient.EXPECT().SeaplaneV1alpha1().Return(v1).AnyTimes()
		v1.EXPECT().Clusters().Return(clusters).AnyTimes()

		var capturedCluster *v1alpha1.Cluster
		clusters.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any()).
			DoAndReturn(func(_ context.Context, c *v1alpha1.Cluster, _ interface{}) (*v1alpha1.Cluster, error) {
				capturedCluster = c
				return &v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{UID: types.UID("cluster-uid")}}, nil
			})

		stubSubnets("vpc-123", "us-gov-east-1a")
		t.RosaRuntime.SeaplaneClient = seaplaneClient

		runSeaplane(t.RosaRuntime)

		Expect(exited).To(BeFalse())
		Expect(capturedCluster).NotTo(BeNil())
		Expect(capturedCluster.Spec.Tags).To(BeEmpty())
	})

	It("exits when more tags than the Platform API allows are supplied", func() {
		tags := make([]string, maxSeaplaneClusterTags+1)
		for i := range tags {
			tags[i] = fmt.Sprintf("tag%d:value", i)
		}
		args.tags = tags
		stubSubnets("vpc-123", "us-gov-east-1a")

		runSeaplane(t.RosaRuntime)
		Expect(exited).To(BeTrue())
	})

	It("exits when a tag is malformed", func() {
		args.tags = []string{"no-delimiter"}
		stubSubnets("vpc-123", "us-gov-east-1a")

		runSeaplane(t.RosaRuntime)
		Expect(exited).To(BeTrue())
	})

	It("exits when cluster name is missing", func() {
		args.clusterName = ""
		runSeaplane(&rosa.Runtime{Reporter: t.RosaRuntime.Reporter})
		Expect(exited).To(BeTrue())
	})

	It("sends the selected channel and proxy settings in the serialized create request", func() {
		originalArgs := args
		DeferCleanup(func() { args = originalArgs })
		DeferCleanup(interactive.SetEnabled, interactive.Enabled())
		interactive.Enable()
		args.channel = " stable-4.22 "
		args.version = ""
		args.httpProxy = "http://10.0.0.226:8080"
		args.httpsProxy = "https://10.0.0.226:8080"
		args.noProxySlice = []string{"quay.io"}

		ctrl := gomock.NewController(GinkgoT())
		seaplaneClient := seaplanemocks.NewMockInterface(ctrl)
		v1 := seaplanemocks.NewMockV1alpha1PublicInterface(ctrl)
		clusters := seaplanemocks.NewMockClusterInterface(ctrl)
		seaplaneClient.EXPECT().SeaplaneV1alpha1().Return(v1).AnyTimes()
		v1.EXPECT().Clusters().Return(clusters).AnyTimes()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			defer GinkgoRecover()
			Expect(req.Method).To(Equal(http.MethodPost))
			Expect(req.URL.Path).To(Equal("/clusters"))
			var request map[string]any
			Expect(json.NewDecoder(req.Body).Decode(&request)).To(Succeed())
			spec := request["spec"].(map[string]any)
			Expect(spec["channel"]).To(Equal("stable-4.22"))
			hosted := spec["hostedCluster"].(map[string]any)
			Expect(hosted["release"].(map[string]any)["image"]).To(BeEmpty())
			Expect(hosted).NotTo(HaveKey("channel"))
			configuration := hosted["configuration"].(map[string]any)
			Expect(configuration["proxy"]).To(Equal(map[string]any{
				"httpProxy":  "http://10.0.0.226:8080",
				"httpsProxy": "https://10.0.0.226:8080",
				"noProxy":    "quay.io",
			}))
			Expect(hosted["platform"].(map[string]any)["type"]).To(Equal("AWS"))
			Expect(request).NotTo(HaveKey("proxy"), "the top-level proxy field is response-only")
			w.Header().Set("Content-Type", "application/json")
			Expect(json.NewEncoder(w).Encode(request)).To(Succeed())
		}))
		DeferCleanup(server.Close)
		baseURL, err := url.Parse(server.URL)
		Expect(err).NotTo(HaveOccurred())
		client, err := rest.NewRESTClient(baseURL, "", rest.ClientContentConfig{Negotiator: runtime.NewClientNegotiator(seaplanescheme.Codecs.WithoutConversion(), schema.GroupVersion{Version: "v1"})}, nil, server.Client())
		Expect(err).NotTo(HaveOccurred())
		v1.EXPECT().RESTClient().Return(client).AnyTimes()
		stubSubnets("vpc-123", "us-east-1a")
		t.RosaRuntime.SeaplaneClient = seaplaneClient
		runSeaplane(t.RosaRuntime)
		Expect(exited).To(BeFalse())
		Expect(t.RosaRuntime.SeaplaneClient).To(BeIdenticalTo(seaplaneClient))
	})

	It("exits when operator roles prefix is missing", func() {
		args.operatorRolesPrefix = ""
		runSeaplane(&rosa.Runtime{Reporter: t.RosaRuntime.Reporter})
		Expect(exited).To(BeTrue())
	})

	It("exits when subnet IDs are missing", func() {
		args.subnetIDs = nil
		runSeaplane(&rosa.Runtime{Reporter: t.RosaRuntime.Reporter})
		Expect(exited).To(BeTrue())
	})

	DescribeTable("rejects invalid release selections before creating a cluster",
		func(channel, image, message string) {
			args.channel, args.version = channel, image
			Expect(runSeaplaneCreate(context.Background(), t.RosaRuntime, nil)).To(MatchError(message))
		},
		Entry("missing", "", "", "specify --channel or a full OCP release image with --version"),
		Entry("blank", " ", "  ", "specify --channel or a full OCP release image with --version"),
		Entry("both", "stable-4.22", "example.test/release:4.22.1",
			"--channel and --version are mutually exclusive for Seaplane cluster creation"),
	)

	It("rejects an invalid network type before creating a cluster", func() {
		args.networkType = "invalid-network-type"
		handler := &seaplaneClusterCreate{}
		err := handler.PreRequest(context.Background(), t.RosaRuntime, newSeaplaneClusterCreateInput())
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("expected a valid network type"))
	})

	It("rejects OpenShiftSDN for Seaplane clusters", func() {
		args.networkType = "OpenShiftSDN"
		handler := &seaplaneClusterCreate{}
		err := handler.PreRequest(context.Background(), t.RosaRuntime, newSeaplaneClusterCreateInput())
		Expect(err).To(MatchError("expected a valid network type. Valid values: [OVNKubernetes]"))
	})

	It("rejects no CNI together with a network type before creating a cluster", func() {
		args.noCni = true
		args.networkType = "OVNKubernetes"
		handler := &seaplaneClusterCreate{}
		err := handler.PreRequest(context.Background(), t.RosaRuntime, newSeaplaneClusterCreateInput())
		Expect(err).To(MatchError("--no-cni and --network-type are mutually exclusive parameters"))
	})

	It("translates no CNI to the Other network type", func() {
		args.noCni = true
		input := &seaplanepathbind.ClusterCreateInput{}
		err := convertNetworkingFlags(input)
		Expect(err).NotTo(HaveOccurred())
		Expect(input.NetworkType).To(Equal("Other"))
	})

	It("exits when DescribeSubnets fails", func() {
		seaplaneDescribeSubnets = func(_ context.Context, _ awssdk.Config, _ string) (*ec2svc.DescribeSubnetsOutput, error) {
			return nil, fmt.Errorf("describe error")
		}
		runSeaplane(t.RosaRuntime)
		Expect(exited).To(BeTrue())
	})

	It("exits when subnet is not found", func() {
		seaplaneDescribeSubnets = func(_ context.Context, _ awssdk.Config, _ string) (*ec2svc.DescribeSubnetsOutput, error) {
			return &ec2svc.DescribeSubnetsOutput{Subnets: []ec2types.Subnet{}}, nil
		}
		runSeaplane(t.RosaRuntime)
		Expect(exited).To(BeTrue())
	})

	It("exits when VPC ID is missing from subnet", func() {
		seaplaneDescribeSubnets = func(_ context.Context, _ awssdk.Config, _ string) (*ec2svc.DescribeSubnetsOutput, error) {
			return &ec2svc.DescribeSubnetsOutput{
				Subnets: []ec2types.Subnet{{AvailabilityZone: awssdk.String("us-east-1a")}},
			}, nil
		}
		runSeaplane(t.RosaRuntime)
		Expect(exited).To(BeTrue())
	})

	It("exits when availability zone is missing from subnet", func() {
		seaplaneDescribeSubnets = func(_ context.Context, _ awssdk.Config, _ string) (*ec2svc.DescribeSubnetsOutput, error) {
			return &ec2svc.DescribeSubnetsOutput{
				Subnets: []ec2types.Subnet{{VpcId: awssdk.String("vpc-123")}},
			}, nil
		}
		runSeaplane(t.RosaRuntime)
		Expect(exited).To(BeTrue())
	})

	It("exits when cluster create fails", func() {
		ctrl := gomock.NewController(GinkgoT())
		seaplaneClient := seaplanemocks.NewMockInterface(ctrl)
		v1 := seaplanemocks.NewMockV1alpha1PublicInterface(ctrl)
		clusters := seaplanemocks.NewMockClusterInterface(ctrl)
		seaplaneClient.EXPECT().SeaplaneV1alpha1().Return(v1).AnyTimes()
		v1.EXPECT().Clusters().Return(clusters).AnyTimes()
		clusters.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any()).
			Return(nil, fmt.Errorf("create error"))

		stubSubnets("vpc-123", "us-gov-east-1a")
		t.RosaRuntime.SeaplaneClient = seaplaneClient

		runSeaplane(t.RosaRuntime)
		Expect(exited).To(BeTrue())
	})
})

var _ = Describe("parseSeaplaneClusterTags", func() {
	It("returns nil for no tags", func() {
		tags, err := parseSeaplaneClusterTags(nil)
		Expect(err).NotTo(HaveOccurred())
		Expect(tags).To(BeNil())
	})

	It("parses colon delimited tags", func() {
		tags, err := parseSeaplaneClusterTags([]string{"cost-center:eng", "owner:platform"})
		Expect(err).NotTo(HaveOccurred())
		Expect(tags).To(Equal(map[string]string{"cost-center": "eng", "owner": "platform"}))
	})

	It("parses space delimited tags", func() {
		tags, err := parseSeaplaneClusterTags([]string{"cost-center eng", "owner platform"})
		Expect(err).NotTo(HaveOccurred())
		Expect(tags).To(Equal(map[string]string{"cost-center": "eng", "owner": "platform"}))
	})

	It("accepts the maximum supported number of tags", func() {
		input := make([]string, maxSeaplaneClusterTags)
		for i := range input {
			input[i] = fmt.Sprintf("tag%d:value", i)
		}
		tags, err := parseSeaplaneClusterTags(input)
		Expect(err).NotTo(HaveOccurred())
		Expect(tags).To(HaveLen(maxSeaplaneClusterTags))
	})

	It("rejects more tags than the Platform API allows", func() {
		input := make([]string, maxSeaplaneClusterTags+1)
		for i := range input {
			input[i] = fmt.Sprintf("tag%d:value", i)
		}
		_, err := parseSeaplaneClusterTags(input)
		Expect(err).To(MatchError(ContainSubstring("a maximum of 23 tags is supported")))
	})

	It("rejects duplicate tag keys", func() {
		_, err := parseSeaplaneClusterTags([]string{"owner:a", "owner:b"})
		Expect(err).To(MatchError(ContainSubstring("user tag keys must be unique")))
	})

	It("rejects a tag without a delimiter", func() {
		_, err := parseSeaplaneClusterTags([]string{"no-delimiter"})
		Expect(err).To(HaveOccurred())
	})
})

var _ = Describe("parseSeaplaneClusterProperties", func() {
	It("returns nil for no properties", func() {
		props, err := parseSeaplaneClusterProperties(nil)
		Expect(err).NotTo(HaveOccurred())
		Expect(props).To(BeNil())
	})

	It("parses key:value and bare-key properties", func() {
		props, err := parseSeaplaneClusterProperties([]string{"zero_egress:true", "team:core", "flag"})
		Expect(err).NotTo(HaveOccurred())
		Expect(props).To(Equal(map[string]string{
			"zero_egress": "true",
			"team":        "core",
			"flag":        "true",
		}))
	})

	It("trims whitespace around keys and values", func() {
		props, err := parseSeaplaneClusterProperties([]string{"zero_egress: true", " team : core "})
		Expect(err).NotTo(HaveOccurred())
		Expect(props).To(Equal(map[string]string{
			"zero_egress": "true",
			"team":        "core",
		}))
	})

	It("keeps colons after the first separator in values", func() {
		props, err := parseSeaplaneClusterProperties([]string{"url:https://example.com"})
		Expect(err).NotTo(HaveOccurred())
		Expect(props).To(Equal(map[string]string{"url": "https://example.com"}))
	})

	It("rejects empty entries", func() {
		_, err := parseSeaplaneClusterProperties([]string{""})
		Expect(err).To(MatchError(ContainSubstring("invalid property")))
	})

	It("rejects entries with an empty key", func() {
		_, err := parseSeaplaneClusterProperties([]string{":value"})
		Expect(err).To(MatchError(ContainSubstring("key is empty")))
	})

	It("last value wins for duplicate keys", func() {
		props, err := parseSeaplaneClusterProperties([]string{"team:a", "team:b"})
		Expect(err).NotTo(HaveOccurred())
		Expect(props).To(Equal(map[string]string{"team": "b"}))
	})
})

var _ = Describe("Platform API custom DNS cluster inputs", func() {
	DescribeTable("maps existing DNS flags into the cluster specification", func(baseDomain, privateZone string) {
		originalDomain, originalZone := args.baseDomain, args.privateHostedZoneID
		DeferCleanup(func() { args.baseDomain, args.privateHostedZoneID = originalDomain, originalZone })
		args.baseDomain, args.privateHostedZoneID = baseDomain, privateZone
		r := rosa.NewRuntime()
		r.Creator = &pkgaws.Creator{AccountID: "123456789012", Partition: "aws"}
		obj := &v1alpha1.Cluster{}
		obj.Spec.HostedCluster.Platform.AWS = &v1alpha1.AWSPlatformSpec{}
		handler := &seaplaneClusterCreate{}
		Expect(handler.PostExpand(context.Background(), r, &seaplanepathbind.ClusterCreateInput{OperatorRolesPrefix: "test"}, obj)).To(Succeed())
		Expect(obj.Spec.HostedCluster.DNS.BaseDomain).To(Equal(strings.TrimSpace(baseDomain)))
		Expect(obj.Spec.HostedCluster.DNS.PrivateZoneID).To(Equal(privateZone))
		Expect(obj.Spec.HostedCluster.DNS.BaseDomainPrefix).To(BeNil())
		Expect(obj.Spec.HostedCluster.DNS.PublicZoneID).To(BeEmpty())
	}, Entry("reserved custom domain", " abcd.0.example.com ", "Z012345"), Entry("service-assigned domain", "", ""))
})

var _ = Describe("encodeSeaplaneClusterCapabilities", func() {
	DescribeTable("encodes valid capability lists",
		func(value string, expected []string) {
			encoded, err := encodeSeaplaneClusterCapabilities("disable-cluster-capabilities", value)
			Expect(err).NotTo(HaveOccurred())
			var decoded []string
			Expect(json.Unmarshal([]byte(encoded), &decoded)).To(Succeed())
			Expect(decoded).To(Equal(expected))
		},
		Entry("single capability", "ImageRegistry", []string{"ImageRegistry"}),
		Entry("comma-separated capabilities", "ImageRegistry,Console", []string{"ImageRegistry", "Console"}),
		Entry("whitespace around entries is trimmed", " ImageRegistry , Console ",
			[]string{"ImageRegistry", "Console"}),
		Entry("duplicates are deduplicated", "ImageRegistry,ImageRegistry",
			[]string{"ImageRegistry"}),
		Entry("duplicates after trimming are deduplicated", "ImageRegistry, ImageRegistry,Console",
			[]string{"ImageRegistry", "Console"}),
	)

	DescribeTable("rejects invalid input",
		func(value string, expectedErrSubstring string) {
			_, err := encodeSeaplaneClusterCapabilities("disable-cluster-capabilities", value)
			Expect(err).To(MatchError(ContainSubstring(expectedErrSubstring)))
		},
		Entry("unknown capability", "ImageRegistry,Bogus", `invalid capability "Bogus"`),
		Entry("empty entry from trailing comma", "ImageRegistry,", "must be a comma-separated list"),
		Entry("empty entry from lone comma", ",", "must be a comma-separated list"),
		Entry("whitespace-only entry", "ImageRegistry, ", "must be a comma-separated list"),
	)

	It("returns an empty string for empty input", func() {
		encoded, err := encodeSeaplaneClusterCapabilities("disable-cluster-capabilities", "")
		Expect(err).NotTo(HaveOccurred())
		Expect(encoded).To(BeEmpty())
	})

	It("returns an empty string for whitespace-only input", func() {
		encoded, err := encodeSeaplaneClusterCapabilities("disable-cluster-capabilities", "   ")
		Expect(err).NotTo(HaveOccurred())
		Expect(encoded).To(BeEmpty())
	})

	It("includes valid values in the error message", func() {
		_, err := encodeSeaplaneClusterCapabilities("disable-cluster-capabilities", "Bogus")
		Expect(err).To(MatchError(ContainSubstring("valid values are:")))
		Expect(err).To(MatchError(ContainSubstring("ImageRegistry")))
	})
})
