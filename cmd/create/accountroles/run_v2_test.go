// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package accountroles

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/spf13/cobra"

	accountrolesv2 "github.com/openshift/rosa/pkg/accountroles/v2"
	rosaaws "github.com/openshift/rosa/pkg/aws"
	"github.com/openshift/rosa/pkg/interactive"
	"github.com/openshift/rosa/pkg/rosa"
	"github.com/openshift/rosa/pkg/seaplane"
	"github.com/openshift/rosa/pkg/test"
)

var _ = Describe("Platform API installer-role arguments", func() {
	BeforeEach(func() {
		mode, err := interactive.GetMode()
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(func() { interactive.SetModeKey(mode) })
		interactive.SetModeKey("")
	})

	DescribeTable("rejects explicit v1 overrides including empty values", func(flag, value string) {
		command := &cobra.Command{}
		command.Flags().String(flag, "", "")
		Expect(command.Flags().Set(flag, value)).To(Succeed())
		Expect(validateV2Flags(command)).To(MatchError(ContainSubstring("--" + flag + " is not supported")))
	},
		Entry("ExternalId", "external-id", "123456789012"),
		Entry("empty ExternalId", "external-id", ""),
		Entry("boundary", "permissions-boundary", ""),
		Entry("version", "version", "4.20"),
		Entry("channel", "channel-group", "stable"),
		Entry("managed policies", "managed-policies", "true"),
		Entry("managed alias", "mp", "true"),
		Entry("force policies", "force-policy-creation", "true"),
		Entry("Classic", "classic", "true"),
		Entry("HCP topology", "hosted-cp", "true"),
		Entry("Route53 role", "route53-role-arn", ""),
		Entry("VPC endpoint role", "vpc-endpoint-role-arn", ""),
	)

	DescribeTable("allows automatic setup", func(mode string) {
		interactive.SetModeKey(mode)
		Expect(validateV2Flags(&cobra.Command{})).To(Succeed())
	}, Entry("default automatic mode", ""), Entry("explicit automatic mode", "auto"))

	It("rejects manual mode", func() {
		interactive.SetModeKey("manual")
		Expect(validateV2Flags(&cobra.Command{})).To(MatchError(ContainSubstring("only --mode auto")))
	})

	It("does not register installer ARN override flags", func() {
		Expect(Cmd.Flags().Lookup("role-arn")).To(BeNil())
		Expect(Cmd.Flags().Lookup("installer-role-arn")).To(BeNil())
	})
})

var _ = Describe("Platform API installer-role command", func() {
	DescribeTable("uses one AWS caller for setup and IAM without OCM login", func(complete bool) {
		originalArgs := args
		originalURL, fromFlag := seaplane.ExplicitURL(), seaplane.FromFlag()
		yesFlag := Cmd.Flags().Lookup("yes")
		originalYes, yesChanged := yesFlag.Value.String(), yesFlag.Changed
		DeferCleanup(func() {
			args = originalArgs
			seaplane.Reset()
			if fromFlag {
				seaplane.SetFromFlag(originalURL)
			} else {
				seaplane.SetURL(originalURL)
			}
			Expect(yesFlag.Value.Set(originalYes)).To(Succeed())
			yesFlag.Changed = yesChanged
		})
		args.prefix, args.path = "Example", "/custom/"
		Expect(Cmd.Flags().Set("yes", "true")).To(Succeed())
		assignment := accountrolesv2.AWSAccountAccessResponse{AssignmentID: "assignment", ResourceVersion: "revision", State: "Pending"}
		config := accountrolesv2.InstallerRoleConfigResponse{
			Assignment: assignment, AccountID: "123456789012", EnvironmentID: "environment", RoleName: "Example-HCP-ROSA-Installer-Role",
			Path: "/custom/", InstallerRoleARN: "arn:aws:iam::123456789012:role/custom/Example-HCP-ROSA-Installer-Role",
			ExternalID: "123456789012", JumpRoleARN: "arn:aws:iam::210987654321:role/jump",
			InstallerManagedPolicyARN: "arn:aws:iam::aws:policy/service-role/ROSAInstallerPolicy",
			RequiredTags:              map[string]string{"red-hat-managed": "true", "seaplane-access": "true"}, ConfigurationRevision: "configuration",
			TrustPolicy: json.RawMessage(`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"sts:AssumeRole","Principal":{"AWS":"arn:aws:iam::210987654321:role/jump"},"Condition":{"StringEquals":{"sts:ExternalId":"123456789012"}}}]}`),
		}
		operations := make(chan string, 12)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer GinkgoRecover()
			Expect(r.Header.Get("Authorization")).To(ContainSubstring("Credential=poc-test/"))
			Expect(r.Header.Get("X-RH-SSO-Authorization")).To(BeEmpty())
			if r.URL.Path != "/" {
				Expect(r.URL.Path).To(HavePrefix("/prod/api/v0/"))
				Expect(r.Header.Get("X-Amz-Account-Id")).To(Equal(config.AccountID))
				if r.Method == http.MethodGet {
					_ = json.NewEncoder(w).Encode(config)
					return
				}
				if r.Method == http.MethodPost {
					_ = json.NewEncoder(w).Encode(assignment)
					return
				}
				if !complete {
					w.WriteHeader(http.StatusConflict)
					_, _ = io.WriteString(w, `{"kind":"Status","reason":"Conflict","message":"configuration changed"}`)
					return
				}
				assignment.State = "Ready"
				assignment.ResourceVersion = "ready-revision"
				_ = json.NewEncoder(w).Encode(assignment)
				return
			}
			Expect(r.ParseForm()).To(Succeed())
			action := r.Form.Get("Action")
			operations <- action
			w.Header().Set("Content-Type", "text/xml")
			if action == "GetRole" {
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, `<ErrorResponse><Error><Code>NoSuchEntity</Code><Message>missing</Message></Error></ErrorResponse>`)
				return
			}
			if action == "CreateRole" {
				Expect(r.Form.Get("RoleName")).To(Equal(config.RoleName))
				Expect(r.Form.Get("Path")).To(Equal(config.Path))
				Expect(r.Form.Get("AssumeRolePolicyDocument")).To(MatchJSON(config.TrustPolicy))
			}
			_, _ = fmt.Fprintf(w, "<%sResponse><%sResult></%sResult></%sResponse>", action, action, action, action)
		}))
		defer server.Close()
		seaplane.Reset()
		seaplane.SetFromFlag(server.URL + "/prod")
		runtime := rosa.NewRuntime()
		runtime.Creator = &rosaaws.Creator{AccountID: config.AccountID, ARN: "arn:aws:iam::123456789012:user/test", Partition: "aws"}
		runtime.Region = "us-east-1"
		runtime.AWSConfig = awssdk.Config{Region: runtime.Region, BaseEndpoint: awssdk.String(server.URL),
			Credentials: awssdk.CredentialsProviderFunc(func(context.Context) (awssdk.Credentials, error) {
				return awssdk.Credentials{AccessKeyID: "poc-test", SecretAccessKey: strings.Repeat("x", 40)}, nil
			}),
		}
		command := &cobra.Command{}
		command.SetContext(context.Background())
		stdout, _, err := test.RunWithOutputCapture(func(r *rosa.Runtime, c *cobra.Command) error {
			return createInstallerRoleV2(c, r)
		}, runtime, command)
		if complete {
			Expect(err).NotTo(HaveOccurred())
			Expect(stdout).To(ContainSubstring("is Ready"))
		} else {
			Expect(err).To(HaveOccurred())
			Expect(stdout).NotTo(ContainSubstring("is Ready"))
		}
		Expect(runtime.OCMClient).To(BeNil())
		close(operations)
		var actual []string
		for operation := range operations {
			actual = append(actual, operation)
		}
		Expect(actual).To(Equal([]string{"GetRole", "GetRole", "CreateRole", "ListAttachedRolePolicies", "AttachRolePolicy", "TagRole"}))
	}, Entry("successful validation", true), Entry("failed validation", false))
})
