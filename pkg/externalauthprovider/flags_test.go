// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package externalauthprovider

import (
	"errors"
	"reflect"

	. "github.com/onsi/ginkgo/v2/dsl/core"
	. "github.com/onsi/gomega"
	cmv1 "github.com/openshift-online/ocm-sdk-go/clustersmgmt/v1"
	"github.com/spf13/cobra"

	"github.com/openshift/rosa/pkg/interactive"
	"github.com/openshift/rosa/pkg/rosa"
	"github.com/openshift/rosa/pkg/test"
)

var _ = Describe("External authentication provider", func() {

	r := rosa.NewRuntime()
	clusterKey := "test-cluster"

	service := NewExternalAuthService(r.OCMClient)
	It("KO: cluster is not ready", func() {
		mockClusterNotReady := test.MockCluster(func(c *cmv1.ClusterBuilder) {
			c.AWS(cmv1.NewAWS().SubnetIDs("subnet-0b761d44d3d9a4663", "subnet-0f87f640e56934cbc"))
			c.Region(cmv1.NewCloudRegion().ID("us-east-1"))
			c.State(cmv1.ClusterStateInstalling)
			c.Hypershift(cmv1.NewHypershift().Enabled(true))
		})

		err := service.IsExternalAuthProviderSupported(mockClusterNotReady, clusterKey)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(Equal("cluster 'test-cluster' is not yet ready"))
	})

	It("KO: a ready cluster is not enabled with external auth provider flag", func() {
		mockClusterReady := test.MockCluster(func(c *cmv1.ClusterBuilder) {
			c.AWS(cmv1.NewAWS().SubnetIDs("subnet-0b761d44d3d9a4663", "subnet-0f87f640e56934cbc"))
			c.Region(cmv1.NewCloudRegion().ID("us-east-1"))
			c.State(cmv1.ClusterStateReady)
			c.Hypershift(cmv1.NewHypershift().Enabled(true))
		})

		err := service.IsExternalAuthProviderSupported(mockClusterReady, clusterKey)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(Equal("External authentication configuration is not enabled for cluster 'test-cluster'\n" +
			"Create a hosted control plane with '--external-auth-providers-enabled' parameter to enabled the configuration"))
	})

	It("KO: non hcp cluster is not supported for external auth provider", func() {
		mockClusterReady := test.MockCluster(func(c *cmv1.ClusterBuilder) {
			c.AWS(cmv1.NewAWS().SubnetIDs("subnet-0b761d44d3d9a4663", "subnet-0f87f640e56934cbc"))
			c.Region(cmv1.NewCloudRegion().ID("us-east-1"))
			c.State(cmv1.ClusterStateReady)
		})

		err := service.IsExternalAuthProviderSupported(mockClusterReady, clusterKey)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(Equal("external authentication provider is only supported for Hosted Control Planes"))
	})

	It("OK: a ready hcp cluster is enabled with external auth provider flag", func() {
		mockClusterReady := test.MockCluster(func(c *cmv1.ClusterBuilder) {
			c.AWS(cmv1.NewAWS().SubnetIDs("subnet-0b761d44d3d9a4663", "subnet-0f87f640e56934cbc"))
			c.Region(cmv1.NewCloudRegion().ID("us-east-1"))
			c.State(cmv1.ClusterStateReady)
			c.Hypershift(cmv1.NewHypershift().Enabled(true))
			c.ExternalAuthConfig(cmv1.NewExternalAuthConfig().Enabled(true))
		})

		err := service.IsExternalAuthProviderSupported(mockClusterReady, clusterKey)
		Expect(err).To(Not(HaveOccurred()))
	})

	It("KO: name is not specified", func() {
		args := &ExternalAuthProvidersArgs{
			issuerAudiences: []string{"abc"},
			issuerUrl:       "https://test.com",
		}
		_, err := CreateExternalAuthConfig(args)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(Equal(
			"'--name', '--issuer-url' and '--issuer-audiences' parameters " +
				"are mandatory for creating an external authentication configuration"))
	})

	It("KO: issuer-audiences is not specified", func() {
		args := &ExternalAuthProvidersArgs{
			name:      "test",
			issuerUrl: "https://test.com",
		}
		_, err := CreateExternalAuthConfig(args)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(Equal(
			"'--name', '--issuer-url' and '--issuer-audiences' parameters are " +
				"mandatory for creating an external authentication configuration"))
	})

	It("KO: issuer-url is not specified", func() {
		args := &ExternalAuthProvidersArgs{
			name:            "test",
			issuerAudiences: []string{"abc"},
		}
		_, err := CreateExternalAuthConfig(args)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(Equal(
			"'--name', '--issuer-url' and '--issuer-audiences' parameters are " +
				"mandatory for creating an external authentication configuration"))
	})

	It("OK: mandatory fields are met", func() {
		args := &ExternalAuthProvidersArgs{
			name:            "test",
			issuerAudiences: []string{"abc"},
			issuerUrl:       "https://local.test",
		}
		_, err := CreateExternalAuthConfig(args)
		Expect(err).To(Not(HaveOccurred()))
	})
})

var _ = Describe("Console client secret prompt", func() {
	// Synthetic values only; they are not credentials.
	const (
		fakeConsoleClientId     = "fake-client-id"
		fakeConsoleClientSecret = "not-a-real-secret"
	)

	var (
		cmd           *cobra.Command
		flagArgs      *ExternalAuthProvidersArgs
		secretPrompts []interactive.Input
	)

	stubSecretPrompt := func(answer string, err error) {
		getSecretInput = func(input interactive.Input) (string, error) {
			secretPrompts = append(secretPrompts, input)
			return answer, err
		}
	}

	BeforeEach(func() {
		originalInteractive := interactive.Enabled()
		originalGetSecretInput := getSecretInput
		DeferCleanup(func() {
			interactive.SetEnabled(originalInteractive)
			getSecretInput = originalGetSecretInput
		})

		secretPrompts = nil
		cmd = &cobra.Command{Use: "test"}
		flagArgs = AddExternalAuthProvidersFlags(cmd, "")

		// Set every flag except the console client secret so no other prompt is reached.
		for flag, value := range map[string]string{
			nameFlag:                      "test-name",
			issuerAudiencesFlag:           "abc",
			issuerUrlFlag:                 "https://local.test",
			issuerCaFileFlag:              "",
			claimMappingUsernameClaimFlag: defaultClaimMappingUsername,
			claimMappingGroupsClaimFlag:   defaultClaimMappingGroups,
			claimValidationRuleFlag:       "",
			consoleClientIdFlag:           fakeConsoleClientId,
		} {
			Expect(cmd.Flags().Set(flag, value)).To(Succeed())
		}
	})

	It("OK: uses the masked password prompt", func() {
		Expect(reflect.ValueOf(getSecretInput).Pointer()).To(
			Equal(reflect.ValueOf(interactive.GetPassword).Pointer()))
	})

	It("OK: prompts without a default and keeps the entered value", func() {
		interactive.Enable()
		stubSecretPrompt(fakeConsoleClientSecret, nil)

		result, err := GetExternalAuthOptions(cmd.Flags(), "", false, flagArgs)
		Expect(err).ToNot(HaveOccurred())

		Expect(secretPrompts).To(HaveLen(1))
		Expect(secretPrompts[0].Question).To(Equal("Console client secret"))
		Expect(secretPrompts[0].Help).To(Equal(cmd.Flags().Lookup(consoleClientSecretFlag).Usage))
		Expect(secretPrompts[0].Default).To(BeNil())
		Expect(secretPrompts[0].Required).To(BeFalse())
		Expect(result.consoleClientId).To(Equal(fakeConsoleClientId))
		Expect(result.consoleClientSecret).To(Equal(fakeConsoleClientSecret))

		externalAuthConfig, err := CreateExternalAuthConfig(result)
		Expect(err).ToNot(HaveOccurred())
		Expect(externalAuthConfig.Clients()).To(HaveLen(1))
		Expect(externalAuthConfig.Clients()[0].ID()).To(Equal(fakeConsoleClientId))
		Expect(externalAuthConfig.Clients()[0].Secret()).To(Equal(fakeConsoleClientSecret))
	})

	It("OK: an escaped empty answer results in an empty secret", func() {
		interactive.Enable()
		stubSecretPrompt(`""`, nil)

		result, err := GetExternalAuthOptions(cmd.Flags(), "", false, flagArgs)
		Expect(err).ToNot(HaveOccurred())
		Expect(secretPrompts).To(HaveLen(1))
		Expect(result.consoleClientSecret).To(BeEmpty())
	})

	It("KO: returns the prompt error", func() {
		interactive.Enable()
		promptErr := errors.New("prompt failed")
		stubSecretPrompt("", promptErr)

		result, err := GetExternalAuthOptions(cmd.Flags(), "", false, flagArgs)
		Expect(err).To(MatchError(promptErr))
		Expect(result).To(BeNil())
	})

	It("OK: does not prompt when the secret is set via flag", func() {
		interactive.Enable()
		stubSecretPrompt("unexpected", nil)
		Expect(cmd.Flags().Set(consoleClientSecretFlag, fakeConsoleClientSecret)).To(Succeed())

		result, err := GetExternalAuthOptions(cmd.Flags(), "", false, flagArgs)
		Expect(err).ToNot(HaveOccurred())
		Expect(secretPrompts).To(BeEmpty())
		Expect(result.consoleClientSecret).To(Equal(fakeConsoleClientSecret))
	})

	It("OK: does not prompt when interactive mode is disabled", func() {
		interactive.SetEnabled(false)
		stubSecretPrompt("unexpected", nil)

		result, err := GetExternalAuthOptions(cmd.Flags(), "", false, flagArgs)
		Expect(err).ToNot(HaveOccurred())
		Expect(secretPrompts).To(BeEmpty())
		Expect(result.consoleClientId).To(Equal(fakeConsoleClientId))
		Expect(result.consoleClientSecret).To(BeEmpty())
	})

	It("OK: keeps the flag value when interactive mode is disabled", func() {
		interactive.SetEnabled(false)
		stubSecretPrompt("unexpected", nil)
		Expect(cmd.Flags().Set(consoleClientSecretFlag, fakeConsoleClientSecret)).To(Succeed())

		result, err := GetExternalAuthOptions(cmd.Flags(), "", false, flagArgs)
		Expect(err).ToNot(HaveOccurred())
		Expect(secretPrompts).To(BeEmpty())
		Expect(result.consoleClientSecret).To(Equal(fakeConsoleClientSecret))
	})

	It("OK: does not prompt when no console client id is provided", func() {
		interactive.Enable()
		stubSecretPrompt("unexpected", nil)
		Expect(cmd.Flags().Set(consoleClientIdFlag, "")).To(Succeed())

		result, err := GetExternalAuthOptions(cmd.Flags(), "", false, flagArgs)
		Expect(err).ToNot(HaveOccurred())
		Expect(secretPrompts).To(BeEmpty())
		Expect(result.consoleClientSecret).To(BeEmpty())
	})
})
