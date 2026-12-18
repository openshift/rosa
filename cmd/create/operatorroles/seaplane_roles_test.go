// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package operatorroles

import (
	"os"
	"testing"

	"go.uber.org/mock/gomock"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	public "github.com/openshift-online/rosa-seaplane-api/api/v1alpha1/public"
	"github.com/openshift-online/rosa-seaplane-api/clientset/platform"

	"github.com/openshift/rosa/pkg/aws"
	"github.com/openshift/rosa/pkg/rosa"
	"github.com/openshift/rosa/pkg/seaplane/mocks"
)

func TestWorkerTrustPolicyParses(t *testing.T) {
	doc := `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":["ec2.amazonaws.com"]},"Action":"sts:AssumeRole"}]}`
	if _, err := aws.ParsePolicyDocument(doc); err != nil {
		t.Fatal(err)
	}
}

var _ = Describe("fetchOperatorRolesFromDiscovery", func() {
	It("requires a Platform API client", func() {
		_, err := fetchOperatorRolesFromDiscovery(rosa.NewRuntime())
		Expect(err).To(MatchError(ContainSubstring("seaplane client not initialized")))
	})

	Context("with a Platform API client", func() {
		var runtime *rosa.Runtime
		var discovery *mocks.MockRoleDiscoveryInterface

		BeforeEach(func() {
			ctrl := gomock.NewController(GinkgoT())
			mockSeaplane := mocks.NewMockInterface(ctrl)
			mockPlatform := mocks.NewMockV1alpha1PublicInterface(ctrl)
			discovery = mocks.NewMockRoleDiscoveryInterface(ctrl)
			mockSeaplane.EXPECT().SeaplaneV1alpha1().Return(mockPlatform)
			mockPlatform.EXPECT().RoleDiscoveries().Return(discovery)
			runtime = rosa.NewRuntime()
			runtime.SeaplaneClient = mockSeaplane
		})

		It("maps operator and worker definitions in order and skips the installer role", func() {
			ingress := public.RoleSpec{
				Name:              "ingress",
				ServiceAccounts:   []string{"system:serviceaccount:openshift-ingress-operator:ingress-operator"},
				ManagedPolicyArns: []string{"arn:aws:iam::aws:policy/service-role/ROSAIngressOperatorPolicy"},
				Description:       "Manages load balancers for OpenShift routes",
				Kind:              public.RoleKindOperatorRole,
			}
			worker := public.RoleSpec{
				Name:              "ROSA-Worker-Role",
				ManagedPolicyArns: []string{"arn:aws:iam::aws:policy/service-role/ROSAWorkerInstancePolicy"},
				Kind:              public.RoleKindWorker,
			}
			discovery.EXPECT().List(gomock.Any(), platform.ListOptions{}).Return(&public.RoleDiscoveryList{
				Items: []public.RoleDiscovery{{Spec: public.RoleDiscoverySpec{
					Version: "0.2.0",
					Roles:   []public.RoleSpec{ingress, {Name: "Installer-Role", Kind: public.RoleKindInstaller}, worker},
				}}},
			}, nil)

			roles, err := fetchOperatorRolesFromDiscovery(runtime)
			Expect(err).NotTo(HaveOccurred())
			Expect(roles).To(Equal([]operatorRoleSpec{
				{
					Name:              ingress.Name,
					ServiceAccounts:   ingress.ServiceAccounts,
					ManagedPolicyArns: ingress.ManagedPolicyArns,
					Description:       ingress.Description,
				},
				{
					Name:              worker.Name,
					ManagedPolicyArns: worker.ManagedPolicyArns,
					IsWorkerRole:      true,
				},
			}))
		})

		It("rejects an empty discovery list", func() {
			discovery.EXPECT().List(gomock.Any(), platform.ListOptions{}).Return(&public.RoleDiscoveryList{}, nil)

			_, err := fetchOperatorRolesFromDiscovery(runtime)
			Expect(err).To(MatchError("expected one role discovery from platform, got 0"))
		})

		It("rejects a discovery with only an installer role", func() {
			discovery.EXPECT().List(gomock.Any(), platform.ListOptions{}).Return(&public.RoleDiscoveryList{
				Items: []public.RoleDiscovery{{Spec: public.RoleDiscoverySpec{
					Version: "0.2.0",
					Roles:   []public.RoleSpec{{Name: "Installer-Role", Kind: public.RoleKindInstaller}},
				}}},
			}, nil)

			_, err := fetchOperatorRolesFromDiscovery(runtime)
			Expect(err).To(MatchError(ContainSubstring("operator role discovery returned no roles (version 0.2.0)")))
		})
	})
})

var _ = Describe("oidcIssuerDomainFromUrl", func() {
	It("derives host and path from a CloudFront issuer with a path", func() {
		domain, err := oidcIssuerDomainFromUrl(
			"https://d1y318c688czkz.cloudfront.net/db9ed6aaa41e4797968f134b49935645")
		Expect(err).NotTo(HaveOccurred())
		Expect(domain).To(Equal("d1y318c688czkz.cloudfront.net/db9ed6aaa41e4797968f134b49935645"))
	})

	It("derives host and path from an S3 issuer with a path", func() {
		domain, err := oidcIssuerDomainFromUrl("https://rh-oidc.s3.us-east-1.amazonaws.com/my-prefix")
		Expect(err).NotTo(HaveOccurred())
		Expect(domain).To(Equal("rh-oidc.s3.us-east-1.amazonaws.com/my-prefix"))
	})

	It("drops query strings, matching how the OIDC provider is registered", func() {
		domain, err := oidcIssuerDomainFromUrl("https://rh-oidc.s3.us-east-1.amazonaws.com/my-prefix?x=1")
		Expect(err).NotTo(HaveOccurred())
		Expect(domain).To(Equal("rh-oidc.s3.us-east-1.amazonaws.com/my-prefix"))
	})

	It("rejects non-https issuer URLs", func() {
		_, err := oidcIssuerDomainFromUrl("http://rh-oidc.s3.us-east-1.amazonaws.com/my-prefix")
		Expect(err).To(MatchError(ContainSubstring("https:// scheme")))
	})

	It("rejects invalid issuer URLs", func() {
		_, err := oidcIssuerDomainFromUrl("not a url")
		Expect(err).To(HaveOccurred())
	})
})

var _ = Describe("runSeaplaneCreateOperatorRoles validation", func() {
	var originalArgs = args
	var exitCode int
	var exited bool

	BeforeEach(func() {
		originalArgs = args
		exitCode = 0
		exited = false
		seaplaneExitFn = func(code int) {
			exitCode = code
			exited = true
		}
	})

	AfterEach(func() {
		args = originalArgs
		seaplaneExitFn = func(code int) { os.Exit(code) }
	})

	It("rejects an empty OIDC config ID", func() {
		args.prefix = "test-prefix"
		args.oidcConfigId = ""
		runSeaplaneCreateOperatorRoles(rosa.NewRuntime())
		Expect(exited).To(BeTrue())
		Expect(exitCode).To(Equal(1))
	})

	It("rejects a flag-like OIDC config ID swallowed from a following flag", func() {
		args.prefix = "test-prefix"
		args.oidcConfigId = "--mode"
		runSeaplaneCreateOperatorRoles(rosa.NewRuntime())
		Expect(exited).To(BeTrue())
		Expect(exitCode).To(Equal(1))
	})

	It("rejects an invalid permissions boundary ARN", func() {
		args.prefix = "test-prefix"
		args.oidcConfigId = "test-oidc-config-id"
		args.permissionsBoundary = "not-an-arn"
		runSeaplaneCreateOperatorRoles(rosa.NewRuntime())
		Expect(exited).To(BeTrue())
		Expect(exitCode).To(Equal(1))
	})
})
