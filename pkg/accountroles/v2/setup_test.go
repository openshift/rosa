// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package v2

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

const (
	testAccountID = "123456789012"
	testCallerARN = "arn:aws:iam::123456789012:user/test-caller"
	testJumpARN   = "arn:aws:iam::210987654321:role/jump-a"
	otherJumpARN  = "arn:aws:iam::210987654321:role/jump-b"
)

func trustFor(jump, account string) string {
	data, _ := json.Marshal(map[string]interface{}{"Version": "2012-10-17", "Statement": []interface{}{
		map[string]interface{}{"Effect": "Allow", "Action": "sts:AssumeRole", "Principal": map[string]interface{}{"AWS": jump},
			"Condition": map[string]interface{}{"StringEquals": map[string]interface{}{"sts:ExternalId": account}}},
	}})
	return string(data)
}

func testConfiguration() *InstallerRoleConfigResponse {
	return &InstallerRoleConfigResponse{
		Assignment: AWSAccountAccessResponse{AssignmentID: "assignment-a", ResourceVersion: "revision-a", State: "Pending"},
		AccountID:  testAccountID, EnvironmentID: "environment-a", RoleName: "Example" + installerSuffix, Path: "/custom/",
		InstallerRoleARN: "arn:aws:iam::123456789012:role/custom/Example" + installerSuffix,
		ExternalID:       testAccountID, JumpRoleARN: testJumpARN,
		InstallerManagedPolicyARN: "arn:aws:iam::aws:policy/service-role/ROSAInstallerPolicy",
		TrustPolicy:               json.RawMessage(trustFor(testJumpARN, testAccountID)),
		RequiredTags:              map[string]string{"red-hat-managed": "true", "seaplane-access": "true", "rosa_role_type": "installer"},
		ConfigurationRevision:     "configuration-a",
	}
}

func testRequest() PrepareInstallerRoleRequest {
	return PrepareInstallerRoleRequest{Prefix: "Example", Path: "/custom/", AccountID: testAccountID, Partition: "aws"}
}

type fakeSetup struct {
	config           *InstallerRoleConfigResponse
	calls            []string
	initializeErr    error
	configurationErr error
	completeErrors   []error
	completion       *AWSAccountAccessResponse
	requests         []ValidateAWSAccountAccessRequest
	onComplete       func()
}

func (f *fakeSetup) Initialize(ctx context.Context, r InitializeAWSAccountAccessRequest) (*AWSAccountAccessResponse, error) {
	f.calls = append(f.calls, "initialize")
	Expect(r).To(Equal(InitializeAWSAccountAccessRequest{Prefix: "Example", Path: "/custom/"}))
	result := f.config.Assignment
	return &result, f.initializeErr
}
func (f *fakeSetup) Configuration(ctx context.Context) (*InstallerRoleConfigResponse, error) {
	f.calls = append(f.calls, "configuration")
	return f.config, f.configurationErr
}
func (f *fakeSetup) Complete(ctx context.Context, r ValidateAWSAccountAccessRequest) (*AWSAccountAccessResponse, error) {
	f.calls = append(f.calls, "complete")
	f.requests = append(f.requests, r)
	if f.onComplete != nil {
		f.onComplete()
	}
	if len(f.completeErrors) > 0 {
		err := f.completeErrors[0]
		f.completeErrors = f.completeErrors[1:]
		return nil, err
	}
	if f.completion != nil {
		return f.completion, nil
	}
	f.config.Assignment.ResourceVersion = "ready-revision"
	f.config.Assignment.State = "Ready"
	result := f.config.Assignment
	return &result, nil
}

type fakeIAM struct {
	role           *iamtypes.Role
	calls          []string
	failure        string
	createConflict bool
	conflictRole   *iamtypes.Role
	pages          int
	getHook        func()
}

func (f *fakeIAM) record(ctx context.Context, operation string) error {
	f.calls = append(f.calls, operation)
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.failure == operation {
		return errors.New("IAM denied " + operation)
	}
	return nil
}
func (f *fakeIAM) GetRole(ctx context.Context, r *iam.GetRoleInput, _ ...func(*iam.Options)) (*iam.GetRoleOutput, error) {
	if err := f.record(ctx, "get"); err != nil {
		return nil, err
	}
	if f.getHook != nil {
		f.getHook()
	}
	if f.role == nil {
		return nil, &iamtypes.NoSuchEntityException{}
	}
	return &iam.GetRoleOutput{Role: f.role}, nil
}
func (f *fakeIAM) CreateRole(ctx context.Context, r *iam.CreateRoleInput, _ ...func(*iam.Options)) (*iam.CreateRoleOutput, error) {
	if err := f.record(ctx, "create"); err != nil {
		return nil, err
	}
	Expect(r.PermissionsBoundary).To(BeNil())
	if f.createConflict {
		f.role = f.conflictRole
		return nil, &iamtypes.EntityAlreadyExistsException{}
	}
	config := testConfiguration()
	f.role = &iamtypes.Role{Arn: aws.String(config.InstallerRoleARN), RoleName: r.RoleName, Path: r.Path,
		AssumeRolePolicyDocument: r.AssumeRolePolicyDocument, Tags: r.Tags}
	return &iam.CreateRoleOutput{Role: f.role}, nil
}
func (f *fakeIAM) UpdateAssumeRolePolicy(ctx context.Context, r *iam.UpdateAssumeRolePolicyInput,
	_ ...func(*iam.Options)) (*iam.UpdateAssumeRolePolicyOutput, error) {
	if err := f.record(ctx, "update"); err != nil {
		return nil, err
	}
	f.role.AssumeRolePolicyDocument = aws.String(url.QueryEscape(aws.ToString(r.PolicyDocument)))
	return &iam.UpdateAssumeRolePolicyOutput{}, nil
}
func (f *fakeIAM) ListAttachedRolePolicies(ctx context.Context, r *iam.ListAttachedRolePoliciesInput,
	_ ...func(*iam.Options)) (*iam.ListAttachedRolePoliciesOutput, error) {
	if err := f.record(ctx, "list"); err != nil {
		return nil, err
	}
	if f.pages > 0 {
		if r.Marker == nil {
			return &iam.ListAttachedRolePoliciesOutput{IsTruncated: true, Marker: aws.String("next")}, nil
		}
		Expect(aws.ToString(r.Marker)).To(Equal("next"))
		return &iam.ListAttachedRolePoliciesOutput{AttachedPolicies: []iamtypes.AttachedPolicy{
			{PolicyArn: aws.String(testConfiguration().InstallerManagedPolicyARN)},
		}}, nil
	}
	return &iam.ListAttachedRolePoliciesOutput{}, nil
}
func (f *fakeIAM) AttachRolePolicy(ctx context.Context, r *iam.AttachRolePolicyInput,
	_ ...func(*iam.Options)) (*iam.AttachRolePolicyOutput, error) {
	if err := f.record(ctx, "attach"); err != nil {
		return nil, err
	}
	Expect(aws.ToString(r.PolicyArn)).To(Equal(testConfiguration().InstallerManagedPolicyARN))
	f.pages = 1
	return &iam.AttachRolePolicyOutput{}, nil
}
func (f *fakeIAM) TagRole(ctx context.Context, r *iam.TagRoleInput, _ ...func(*iam.Options)) (*iam.TagRoleOutput, error) {
	if err := f.record(ctx, "tag"); err != nil {
		return nil, err
	}
	return &iam.TagRoleOutput{}, nil
}

func existingRole(policy string) *iamtypes.Role {
	config := testConfiguration()
	return &iamtypes.Role{RoleName: aws.String(config.RoleName), Arn: aws.String(config.InstallerRoleARN),
		Path: aws.String(config.Path), AssumeRolePolicyDocument: aws.String(url.QueryEscape(policy)), Tags: iamTags(config.RequiredTags)}
}

var _ = Describe("Installer-role workflow", func() {
	var setup *fakeSetup
	var client *fakeIAM
	BeforeEach(func() { setup = &fakeSetup{config: testConfiguration()}; client = &fakeIAM{} })

	It("creates only the selected installer role and completes the exact configuration", func() {
		plan, err := PrepareInstallerRole(context.Background(), setup, client, testRequest())
		Expect(err).NotTo(HaveOccurred())
		Expect(plan.Create).To(BeTrue())
		Expect(client.calls).To(Equal([]string{"get"}), "planning must leave IAM unchanged")
		result, err := ApplyInstallerRole(context.Background(), setup, client, plan)
		Expect(err).NotTo(HaveOccurred())
		Expect(result.State).To(Equal("Ready"))
		Expect(client.calls).To(Equal([]string{"get", "get", "create", "list", "attach", "tag"}))
		Expect(aws.ToString(client.role.Path)).To(Equal("/custom/"))
		Expect(setup.requests).To(Equal([]ValidateAWSAccountAccessRequest{
			{AssignmentID: "assignment-a", ResourceVersion: "revision-a", ConfigurationRevision: "configuration-a"},
		}))
	})

	It("is idempotent after Ready and does not duplicate trust or attached policies", func() {
		for range 2 {
			plan, err := PrepareInstallerRole(context.Background(), setup, client, testRequest())
			Expect(err).NotTo(HaveOccurred())
			_, err = ApplyInstallerRole(context.Background(), setup, client, plan)
			Expect(err).NotTo(HaveOccurred())
		}
		Expect(client.calls).To(ContainElement("create"))
		Expect(strings.Count(strings.Join(client.calls, ","), "create")).To(Equal(1))
		Expect(strings.Count(strings.Join(client.calls, ","), "attach")).To(Equal(1))
		Expect(client.calls).NotTo(ContainElement("update"))
		Expect(setup.requests[0].AssignmentID).To(Equal(setup.requests[1].AssignmentID))
	})

	It("adds a second environment while retaining the first and its boundary", func() {
		original := trustFor(otherJumpARN, testAccountID)
		client.role = existingRole(original)
		boundary := &iamtypes.AttachedPermissionsBoundary{PermissionsBoundaryArn: aws.String("arn:aws:iam::123456789012:policy/boundary")}
		client.role.PermissionsBoundary = boundary
		client.role.Tags = append(client.role.Tags, iamtypes.Tag{Key: aws.String("other-environment"), Value: aws.String("preserve")})
		plan, err := PrepareInstallerRole(context.Background(), setup, client, testRequest())
		Expect(err).NotTo(HaveOccurred())
		Expect(plan.TrustChanged).To(BeTrue())
		_, err = ApplyInstallerRole(context.Background(), setup, client, plan)
		Expect(err).NotTo(HaveOccurred())
		policy, err := url.QueryUnescape(aws.ToString(client.role.AssumeRolePolicyDocument))
		Expect(err).NotTo(HaveOccurred())
		Expect(policy).To(ContainSubstring(otherJumpARN))
		Expect(policy).To(ContainSubstring(testJumpARN))
		Expect(client.role.PermissionsBoundary).To(BeIdenticalTo(boundary))
		Expect(client.role.Tags).To(ContainElement(iamtypes.Tag{Key: aws.String("other-environment"), Value: aws.String("preserve")}))
		Expect(client.calls).NotTo(ContainElement("create"))
	})

	It("merges from the latest trust rather than the policy displayed in the plan", func() {
		client.role = existingRole(trustFor(otherJumpARN, testAccountID))
		plan, err := PrepareInstallerRole(context.Background(), setup, client, testRequest())
		Expect(err).NotTo(HaveOccurred())
		fresh, _, err := mergeTrust(trustFor(otherJumpARN, testAccountID), "arn:aws:iam::210987654321:role/jump-c", testAccountID)
		Expect(err).NotTo(HaveOccurred())
		client.role.AssumeRolePolicyDocument = aws.String(fresh)
		_, err = ApplyInstallerRole(context.Background(), setup, client, plan)
		Expect(err).NotTo(HaveOccurred())
		policy, _ := url.QueryUnescape(aws.ToString(client.role.AssumeRolePolicyDocument))
		Expect(policy).To(ContainSubstring("jump-c"))
	})

	DescribeTable("refuses incompatible existing roles before IAM mutation", func(change func(*iamtypes.Role)) {
		client.role = existingRole(trustFor(testJumpARN, testAccountID))
		change(client.role)
		_, err := PrepareInstallerRole(context.Background(), setup, client, testRequest())
		Expect(err).To(HaveOccurred())
		Expect(client.calls).To(Equal([]string{"get"}))
	},
		Entry("wrong path", func(r *iamtypes.Role) { r.Path = aws.String("/other/") }),
		Entry("wrong ARN", func(r *iamtypes.Role) { r.Arn = aws.String("arn:aws:iam::999999999999:role/other") }),
		Entry("unmanaged", func(r *iamtypes.Role) { r.Tags = nil }),
		Entry("conflicting role marker", func(r *iamtypes.Role) {
			r.Tags = append(r.Tags, iamtypes.Tag{Key: aws.String("rosa_role_type"), Value: aws.String("support")})
		}),
		Entry("wrong external ID", func(r *iamtypes.Role) { r.AssumeRolePolicyDocument = aws.String(trustFor(testJumpARN, "different")) }),
	)

	DescribeTable("validates configuration before reading IAM", func(change func(*InstallerRoleConfigResponse)) {
		change(setup.config)
		_, err := PrepareInstallerRole(context.Background(), setup, client, testRequest())
		Expect(err).To(HaveOccurred())
		Expect(client.calls).To(BeEmpty())
	},
		Entry("account", func(c *InstallerRoleConfigResponse) { c.AccountID = "999999999999" }),
		Entry("ExternalId", func(c *InstallerRoleConfigResponse) { c.ExternalID = "override" }),
		Entry("environment", func(c *InstallerRoleConfigResponse) { c.EnvironmentID = "" }),
		Entry("assignment", func(c *InstallerRoleConfigResponse) { c.Assignment.AssignmentID = "" }),
		Entry("revision", func(c *InstallerRoleConfigResponse) { c.ConfigurationRevision = "" }),
		Entry("policy", func(c *InstallerRoleConfigResponse) {
			c.InstallerManagedPolicyARN = "arn:aws:iam::aws:policy/AdministratorAccess"
		}),
		Entry("jump", func(c *InstallerRoleConfigResponse) { c.JumpRoleARN = "arn:aws:iam::210987654321:root" }),
		Entry("tags", func(c *InstallerRoleConfigResponse) { c.RequiredTags = nil }),
		Entry("trust", func(c *InstallerRoleConfigResponse) {
			c.TrustPolicy = json.RawMessage(trustFor(testJumpARN, "different"))
		}),
	)

	It("rejects oversize prefixes without truncation or API calls", func() {
		request := testRequest()
		request.Prefix = strings.Repeat("a", 65-len(installerSuffix))
		_, err := PrepareInstallerRole(context.Background(), setup, client, request)
		Expect(err).To(MatchError(ContainSubstring("prefix")))
		Expect(setup.calls).To(BeEmpty())
		request.Prefix = strings.Repeat("a", 64-len(installerSuffix))
		Expect(request.Validate()).To(Succeed())
	})

	DescribeTable("rejects malformed paths", func(path string) {
		request := testRequest()
		request.Path = path
		Expect(request.Validate()).NotTo(Succeed())
	}, Entry("no leading slash", "custom/"), Entry("no trailing slash", "/custom"), Entry("space", "/bad path/"), Entry("too long", "/"+strings.Repeat("a", 511)+"/"))

	It("reads back and checks a concurrent CreateRole conflict", func() {
		plan, err := PrepareInstallerRole(context.Background(), setup, client, testRequest())
		Expect(err).NotTo(HaveOccurred())
		client.createConflict = true
		client.conflictRole = existingRole(trustFor(otherJumpARN, testAccountID))
		_, err = ApplyInstallerRole(context.Background(), setup, client, plan)
		Expect(err).NotTo(HaveOccurred())
		Expect(client.calls).To(ContainElement("update"))
	})

	It("does not adopt an unmanaged role created concurrently", func() {
		plan, err := PrepareInstallerRole(context.Background(), setup, client, testRequest())
		Expect(err).NotTo(HaveOccurred())
		client.createConflict = true
		client.conflictRole = existingRole(trustFor(testJumpARN, testAccountID))
		client.conflictRole.Tags = nil
		_, err = ApplyInstallerRole(context.Background(), setup, client, plan)
		Expect(err).To(MatchError(ContainSubstring("compatible managed")))
		Expect(client.calls).NotTo(ContainElement("attach"))
		Expect(setup.requests).To(BeEmpty())
	})

	DescribeTable("stops before completion after IAM errors", func(operation string) {
		plan, err := PrepareInstallerRole(context.Background(), setup, client, testRequest())
		Expect(err).NotTo(HaveOccurred())
		client.failure = operation
		_, err = ApplyInstallerRole(context.Background(), setup, client, plan)
		Expect(err).To(MatchError(ContainSubstring("IAM denied")))
		Expect(setup.requests).To(BeEmpty())
	}, Entry("read", "get"), Entry("create", "create"), Entry("list", "list"), Entry("attach", "attach"), Entry("tag", "tag"))

	It("reuses a Pending assignment after a partial IAM failure", func() {
		plan, err := PrepareInstallerRole(context.Background(), setup, client, testRequest())
		Expect(err).NotTo(HaveOccurred())
		client.failure = "attach"
		_, err = ApplyInstallerRole(context.Background(), setup, client, plan)
		Expect(err).To(HaveOccurred())
		client.failure = ""
		retry, err := PrepareInstallerRole(context.Background(), setup, client, testRequest())
		Expect(err).NotTo(HaveOccurred())
		Expect(retry.Create).To(BeFalse())
		Expect(retry.Configuration.Assignment.AssignmentID).To(Equal(plan.Configuration.Assignment.AssignmentID))
		_, err = ApplyInstallerRole(context.Background(), setup, client, retry)
		Expect(err).NotTo(HaveOccurred())
	})

	It("propagates cancellation without completing setup", func() {
		plan, err := PrepareInstallerRole(context.Background(), setup, client, testRequest())
		Expect(err).NotTo(HaveOccurred())
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err = ApplyInstallerRole(ctx, setup, client, plan)
		Expect(errors.Is(err, context.Canceled)).To(BeTrue())
		Expect(setup.requests).To(BeEmpty())
	})

	It("reports API selection conflicts without touching IAM", func() {
		setup.initializeErr = apierrors.NewConflict(schema.GroupResource{Resource: "account-access"}, "account", errors.New("prefix changed"))
		_, err := PrepareInstallerRole(context.Background(), setup, client, testRequest())
		Expect(apierrors.IsConflict(err)).To(BeTrue())
		Expect(client.calls).To(BeEmpty())
	})
})

var _ = Describe("Setup completion", func() {
	var setup *fakeSetup
	BeforeEach(func() { setup = &fakeSetup{config: testConfiguration()} })
	It("retries transient propagation failures", func() {
		setup.completeErrors = []error{apierrors.NewServiceUnavailable("IAM propagation")}
		result, err := completeSetup(context.Background(), setup, setup.config, time.Millisecond, time.Second)
		Expect(err).NotTo(HaveOccurred())
		Expect(result.State).To(Equal("Ready"))
		Expect(setup.requests).To(HaveLen(2))
	})

	It("refreshes the revision after failed revalidation changes Ready to Pending", func() {
		setup.config.Assignment.State = "Ready"
		setup.completeErrors = []error{&apierrors.StatusError{ErrStatus: metav1.Status{Code: 422, Message: "IAM not propagated"}}}
		setup.onComplete = func() {
			setup.config.Assignment.State = "Pending"
			setup.config.Assignment.ResourceVersion = "pending-revision"
		}
		result, err := completeSetup(context.Background(), setup, setup.config, time.Millisecond, time.Second)
		Expect(err).NotTo(HaveOccurred())
		Expect(result.State).To(Equal("Ready"))
		Expect(setup.requests[0].ResourceVersion).To(Equal("revision-a"))
		Expect(setup.requests[1].ResourceVersion).To(Equal("pending-revision"))
	})
	It("stops retrying when the service configuration changes", func() {
		setup.completeErrors = []error{apierrors.NewServiceUnavailable("IAM propagation")}
		setup.onComplete = func() { setup.config.ConfigurationRevision = "new-config" }
		_, err := completeSetup(context.Background(), setup, setup.config, time.Millisecond, time.Second)
		Expect(err).To(MatchError(ContainSubstring("configuration changed")))
		Expect(setup.requests).To(HaveLen(1))
	})
	It("does not retry concurrency conflicts", func() {
		setup.completeErrors = []error{&apierrors.StatusError{ErrStatus: metav1.Status{Code: 409, Message: "stale assignment"}}}
		_, err := completeSetup(context.Background(), setup, setup.config, time.Millisecond, time.Second)
		Expect(err).To(HaveOccurred())
		Expect(setup.requests).To(HaveLen(1))
		Expect(strings.Count(err.Error(), "stale assignment")).To(Equal(1))
	})
	It("bounds retries and retains the underlying propagation error", func() {
		ctx, cancel := context.WithCancel(context.Background())
		setup.onComplete = cancel
		setup.completeErrors = []error{apierrors.NewServiceUnavailable("not propagated")}
		_, err := completeSetup(ctx, setup, setup.config, time.Millisecond, time.Second)
		Expect(errors.Is(err, context.Canceled)).To(BeTrue())
		Expect(err).To(MatchError(ContainSubstring("not propagated")))
	})
	It("requires a matching Ready assignment", func() {
		setup.completion = &AWSAccountAccessResponse{AssignmentID: "different", ResourceVersion: "revision", State: "Ready"}
		_, err := completeSetup(context.Background(), setup, setup.config, time.Millisecond, time.Second)
		Expect(err).To(MatchError(ContainSubstring("expected Ready")))
	})
})

var _ = Describe("Account-access resourceVersion contract", func() {
	It("uses the API resourceVersion throughout initialization, configuration and completion", func() {
		const initial = `{"assignmentId":"11111111-1111-4111-8111-111111111111","resourceVersion":"22222222-2222-4222-8222-222222222222","state":"Pending"}`
		const ready = `{"assignmentId":"11111111-1111-4111-8111-111111111111","resourceVersion":"33333333-3333-4333-8333-333333333333","state":"Ready"}`
		configJSON := `{
   "assignment":` + initial + `,
   "accountId":"123456789012","environmentId":"environment-a",
   "roleName":"Example-HCP-ROSA-Installer-Role","path":"/custom/",
   "installerRoleArn":"arn:aws:iam::123456789012:role/custom/Example-HCP-ROSA-Installer-Role",
   "externalId":"123456789012","jumpRoleArn":"arn:aws:iam::210987654321:role/jump-a",
   "installerManagedPolicyArn":"arn:aws:iam::aws:policy/service-role/ROSAInstallerPolicy",
   "trustPolicy":` + trustFor(testJumpARN, testAccountID) + `,
   "requiredTags":{"red-hat-managed":"true","seaplane-access":"true"},
   "configurationRevision":"configuration-a"
  }`
		var completionReceived atomic.Bool
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer GinkgoRecover()
			switch r.Method + " " + r.URL.Path {
			case "POST /prod/api/v0/aws-account-access":
				w.WriteHeader(http.StatusCreated)
				_, _ = io.WriteString(w, initial)
			case "GET /prod/api/v0/installer-role-config":
				_, _ = io.WriteString(w, configJSON)
			case "PUT /prod/api/v0/aws-account-access":
				body, err := io.ReadAll(r.Body)
				Expect(err).NotTo(HaveOccurred())
				Expect(body).To(MatchJSON(`{"assignmentId":"11111111-1111-4111-8111-111111111111","resourceVersion":"22222222-2222-4222-8222-222222222222","configurationRevision":"configuration-a"}`))
				completionReceived.Store(true)
				_, _ = io.WriteString(w, ready)
			default:
				Fail("unexpected account-access request: " + r.Method + " " + r.URL.Path)
			}
		}))
		defer server.Close()
		setup, err := NewClient(server.URL+"/prod", testAWSConfig(), "us-east-1", testAccountID, testCallerARN)
		Expect(err).NotTo(HaveOccurred())
		iamClient := &fakeIAM{}
		plan, err := PrepareInstallerRole(context.Background(), setup, iamClient, testRequest())
		Expect(err).NotTo(HaveOccurred())
		Expect(plan.Configuration.Assignment.ResourceVersion).To(Equal("22222222-2222-4222-8222-222222222222"))
		result, err := ApplyInstallerRole(context.Background(), setup, iamClient, plan)
		Expect(err).NotTo(HaveOccurred())
		Expect(completionReceived.Load()).To(BeTrue())
		Expect(result.ResourceVersion).To(Equal("33333333-3333-4333-8333-333333333333"))
		Expect(result.State).To(Equal("Ready"))
	})

	It("rejects a missing resourceVersion", func() {
		config := testConfiguration()
		initialized := config.Assignment
		initialized.ResourceVersion = ""
		Expect(validateConfiguration(testRequest(), &initialized, config)).To(
			MatchError(ContainSubstring("missing assignmentId or resourceVersion")))
	})

	DescribeTable("rejects an assignment changed between initialization and configuration", func(change func(*AWSAccountAccessResponse)) {
		config := testConfiguration()
		initialized := config.Assignment
		change(&config.Assignment)
		Expect(validateConfiguration(testRequest(), &initialized, config)).To(
			MatchError(ContainSubstring("assignment changed between initialization and configuration")))
	},
		Entry("resource version", func(a *AWSAccountAccessResponse) { a.ResourceVersion = "new-resource-version" }),
		Entry("assignment ID", func(a *AWSAccountAccessResponse) { a.AssignmentID = "different-assignment" }),
		Entry("state", func(a *AWSAccountAccessResponse) { a.State = "Ready" }),
	)
})
