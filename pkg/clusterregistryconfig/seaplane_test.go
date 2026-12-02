// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package clusterregistryconfig

import (
	"encoding/json"
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/spf13/cobra"
)

func buildRegistryConfig(values map[string]string) (*SeaplaneRegistryConfig, error) {
	cmd := &cobra.Command{}
	args := AddClusterRegistryConfigFlags(cmd)
	for name, value := range values {
		Expect(cmd.Flags().Set(name, value)).To(Succeed())
	}
	return BuildSeaplaneRegistryConfig(args, SeaplaneRegistryConfigChanges{
		AllowedRegistries:          cmd.Flags().Changed(allowedRegistriesFlag),
		BlockedRegistries:          cmd.Flags().Changed(blockedRegistriesFlag),
		InsecureRegistries:         cmd.Flags().Changed(insecureRegistriesFlag),
		AllowedRegistriesForImport: cmd.Flags().Changed(allowedRegistriesForImportFlag),
		AdditionalTrustedCA:        cmd.Flags().Changed(additionalTrustedCaPathFlag),
		PlatformAllowlist:          cmd.Flags().Changed(platformAllowlistFlag),
	})
}

var _ = Describe("BuildSeaplaneRegistryConfig", func() {
	It("ignores values for options that were not explicitly changed", func() {
		args := &ClusterRegistryConfigArgs{
			allowedRegistries:          []string{"quay.io"},
			blockedRegistries:          []string{"blocked.example.com"},
			allowedRegistriesForImport: "invalid",
			additionalTrustedCa:        "missing-file.json",
		}
		config, err := BuildSeaplaneRegistryConfig(args, SeaplaneRegistryConfigChanges{})
		Expect(err).NotTo(HaveOccurred())
		Expect(config).To(BeNil())
		config, err = BuildSeaplaneRegistryConfig(args, SeaplaneRegistryConfigChanges{BlockedRegistries: true})
		Expect(err).NotTo(HaveOccurred())
		Expect(config.BlockedRegistries).To(MatchJSON(`["blocked.example.com"]`))
		Expect(config.AllowedRegistries).To(BeNil())
		Expect(config.AllowedRegistriesForImport).To(BeNil())
		Expect(config.AdditionalTrustedCA).To(BeNil())
	})

	It("leaves registry configuration absent when no flag is supplied", func() {
		config, err := buildRegistryConfig(nil)
		Expect(err).NotTo(HaveOccurred())
		Expect(config).To(BeNil())
	})

	It("encodes comma-separated registries without modifying their wildcard or port syntax", func() {
		config, err := buildRegistryConfig(map[string]string{
			blockedRegistriesFlag:  "blocked.example.com,*.blocked.example.com",
			insecureRegistriesFlag: "internal.example.com:5000",
		})
		Expect(err).NotTo(HaveOccurred())
		encoded, err := json.Marshal(config.ImagePatch())
		Expect(err).NotTo(HaveOccurred())
		Expect(encoded).To(MatchJSON(`{"registrySources":{
			"blockedRegistries":["blocked.example.com","*.blocked.example.com"],
			"insecureRegistries":["internal.example.com:5000"]}}`))
		Expect(config.AllowedRegistries).To(BeNil())
		Expect(config.AllowedRegistriesForImport).To(BeNil())
		Expect(config.AdditionalTrustedCA).To(BeNil())
	})

	DescribeTable("encodes explicit empty registry lists as arrays", func(value string) {
		config, err := buildRegistryConfig(map[string]string{
			allowedRegistriesFlag: value, blockedRegistriesFlag: value, insecureRegistriesFlag: value, allowedRegistriesForImportFlag: value,
		})
		Expect(err).NotTo(HaveOccurred())
		encoded, err := json.Marshal(config.ImagePatch())
		Expect(err).NotTo(HaveOccurred())
		Expect(encoded).To(MatchJSON(`{"registrySources":{
			"allowedRegistries":[],"blockedRegistries":[],"insecureRegistries":[]},
			"allowedRegistriesForImport":[]}`))
	}, Entry("empty value", ""), Entry("ROSA removal sentinel", `""`))

	It("allows clearing one registry mode while setting the other", func() {
		config, err := buildRegistryConfig(map[string]string{
			allowedRegistriesFlag: "", blockedRegistriesFlag: "blocked.example.com",
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(config.AllowedRegistries).To(MatchJSON(`[]`))
		Expect(config.BlockedRegistries).To(MatchJSON(`["blocked.example.com"]`))
	})

	It("rejects simultaneous nonempty allowed and blocked lists", func() {
		_, err := buildRegistryConfig(map[string]string{
			allowedRegistriesFlag: "quay.io", blockedRegistriesFlag: "blocked.example.com",
		})
		Expect(err).To(MatchError("allowed registries and blocked registries are mutually exclusive fields"))
	})

	It("converts import locations deterministically, preserving ports and security values", func() {
		config, err := buildRegistryConfig(map[string]string{
			allowedRegistriesForImportFlag: "z.example.com:5000:true,a.example.com:false",
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(config.AllowedRegistriesForImport).To(MatchJSON(`[
			{"domainName":"a.example.com"}, {"domainName":"z.example.com:5000","insecure":true}]`))
		Expect(config.AllowedRegistries).To(BeNil())
	})

	It("rejects malformed import security values", func() {
		_, err := buildRegistryConfig(map[string]string{allowedRegistriesForImportFlag: "registry.example.com:invalid"})
		Expect(err).To(MatchError(ContainSubstring("expected valid allowed registries for import values")))
	})

	It("reads registry CA file contents rather than passing its path", func() {
		file := filepath.Join(GinkgoT().TempDir(), "registry-ca.json")
		Expect(os.WriteFile(file, []byte(`{"registry.example.com:5000":"test certificate"}`), 0600)).To(Succeed())
		config, err := buildRegistryConfig(map[string]string{additionalTrustedCaPathFlag: file})
		Expect(err).NotTo(HaveOccurred())
		Expect(config.AdditionalTrustedCA).To(MatchJSON(`{"registry.example.com:5000":"test certificate"}`))
		Expect(config.ImagePatch()).To(BeEmpty())
	})

	DescribeTable("clears the CA map explicitly", func(value string) {
		config, err := buildRegistryConfig(map[string]string{additionalTrustedCaPathFlag: value})
		Expect(err).NotTo(HaveOccurred())
		Expect(config.AdditionalTrustedCA).To(MatchJSON(`null`))
	}, Entry("empty flag value", ""), Entry("ROSA removal sentinel", `""`))

	It("uses null for an empty CA file so the pinned API clears existing keys", func() {
		file := filepath.Join(GinkgoT().TempDir(), "empty.json")
		Expect(os.WriteFile(file, []byte(`{}`), 0600)).To(Succeed())
		config, err := buildRegistryConfig(map[string]string{additionalTrustedCaPathFlag: file})
		Expect(err).NotTo(HaveOccurred())
		Expect(config.AdditionalTrustedCA).To(MatchJSON(`null`))
	})

	It("reports unreadable and malformed CA files", func() {
		file := filepath.Join(GinkgoT().TempDir(), "ca.json")
		_, err := buildRegistryConfig(map[string]string{additionalTrustedCaPathFlag: file})
		Expect(err).To(MatchError(ContainSubstring("failed to read registry additional trusted CA file")))
		Expect(os.WriteFile(file, []byte(`{"registry.example.com":true}`), 0600)).To(Succeed())
		_, err = buildRegistryConfig(map[string]string{additionalTrustedCaPathFlag: file})
		Expect(err).To(HaveOccurred())
	})

	It("rejects the OCM-only platform allowlist flag", func() {
		_, err := buildRegistryConfig(map[string]string{platformAllowlistFlag: "allowlist-id"})
		Expect(err).To(MatchError("--registry-config-platform-allowlist is not supported for Platform API clusters"))
	})
})
