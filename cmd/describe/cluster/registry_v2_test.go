// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package cluster

import (
	"encoding/json"
	"strings"

	"sigs.k8s.io/yaml"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	v1alpha1 "github.com/openshift-online/rosa-seaplane-api/api/v1alpha1/public"
)

var _ = Describe("Platform API registry describe output", func() {
	It("reports registry settings using the existing text and structured field names", func() {
		cluster := &v1alpha1.Cluster{}
		cluster.Spec.HostedCluster.Configuration = &v1alpha1.ClusterConfiguration{
			Image: &v1alpha1.ImageConfiguration{
				RegistrySources: &v1alpha1.RegistrySources{
					AllowedRegistries:  []string{"quay.io", "registry.redhat.io"},
					InsecureRegistries: []string{"internal.example.com:5000"},
				},
				AllowedRegistriesForImport: []v1alpha1.RegistryLocation{
					{DomainName: "quay.io"}, {DomainName: "internal.example.com:5000", Insecure: true},
				},
			},
		}
		cluster.Spec.RegistryAdditionalTrustedCA = map[string]string{
			"z.example.com": "certificate Z", "a.example.com:5000": "certificate A",
		}
		result := seaplaneClusterToMap(cluster, nil, nil, "")
		encoded, err := json.Marshal(result["registry_config"])
		Expect(err).NotTo(HaveOccurred())
		Expect(encoded).To(MatchJSON(`{
			"registry_sources":{"allowed_registries":["quay.io","registry.redhat.io"],
				"insecure_registries":["internal.example.com:5000"]},
			"allowed_registries_for_import":[{"domain_name":"quay.io","insecure":false},
				{"domain_name":"internal.example.com:5000","insecure":true}],
			"additional_trusted_ca":{"a.example.com:5000":"REDACTED","z.example.com":"REDACTED"}}`))
		text := seaplaneClusterToString(cluster, nil, nil)
		Expect(text).To(ContainSubstring("Registry Configuration:\n"))
		Expect(text).To(ContainSubstring("Allowed Registries:      quay.io,registry.redhat.io"))
		Expect(text).To(ContainSubstring("Insecure Registries:     internal.example.com:5000"))
		Expect(text).To(ContainSubstring("Domain Name:          internal.example.com:5000"))
		Expect(text).To(ContainSubstring("Insecure:             true"))
		Expect(strings.Index(text, "a.example.com:5000: REDACTED")).To(
			BeNumerically("<", strings.Index(text, "z.example.com: REDACTED")))
		yamlOutput, err := yaml.Marshal(result)
		Expect(err).NotTo(HaveOccurred())
		for _, output := range []string{string(encoded), string(yamlOutput), text} {
			Expect(output).NotTo(ContainSubstring("certificate A"))
			Expect(output).NotTo(ContainSubstring("certificate Z"))
		}
		Expect(cluster.Spec.RegistryAdditionalTrustedCA["a.example.com:5000"]).To(Equal("certificate A"))
	})

	It("reports a blocked registry list", func() {
		cluster := &v1alpha1.Cluster{}
		cluster.Spec.HostedCluster.Configuration = &v1alpha1.ClusterConfiguration{
			Image: &v1alpha1.ImageConfiguration{RegistrySources: &v1alpha1.RegistrySources{
				BlockedRegistries: []string{"blocked.example.com"},
			}},
		}
		Expect(seaplaneClusterToString(cluster, nil, nil)).To(
			ContainSubstring("Blocked Registries:      blocked.example.com"))
	})

	It("reports CA-only configuration", func() {
		cluster := &v1alpha1.Cluster{}
		cluster.Spec.RegistryAdditionalTrustedCA = map[string]string{"internal.example.com": "certificate"}
		Expect(registryConfigToMap(cluster)).To(HaveKey("additional_trusted_ca"))
		Expect(registryConfigToString(cluster)).To(ContainSubstring("internal.example.com: REDACTED"))
	})

	It("omits registry output when settings are absent or cleared", func() {
		cluster := &v1alpha1.Cluster{}
		Expect(seaplaneClusterToMap(cluster, nil, nil, "")).NotTo(HaveKey("registry_config"))
		cluster.Spec.HostedCluster.Configuration = &v1alpha1.ClusterConfiguration{
			Image: &v1alpha1.ImageConfiguration{RegistrySources: &v1alpha1.RegistrySources{}},
		}
		cluster.Spec.RegistryAdditionalTrustedCA = map[string]string{}
		Expect(seaplaneClusterToMap(cluster, nil, nil, "")).NotTo(HaveKey("registry_config"))
		Expect(seaplaneClusterToString(cluster, nil, nil)).NotTo(ContainSubstring("Registry Configuration:"))
	})
})
