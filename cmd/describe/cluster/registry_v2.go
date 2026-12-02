// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package cluster

import (
	"fmt"
	"sort"
	"strings"

	v1alpha1 "github.com/openshift-online/rosa-seaplane-api/api/v1alpha1/public"
)

func registryConfigToMap(cluster *v1alpha1.Cluster) map[string]any {
	result := map[string]any{}
	configuration := cluster.Spec.HostedCluster.Configuration
	if configuration != nil && configuration.Image != nil {
		image := configuration.Image
		if image.RegistrySources != nil {
			sources := map[string]any{}
			if len(image.RegistrySources.AllowedRegistries) > 0 {
				sources["allowed_registries"] = image.RegistrySources.AllowedRegistries
			}
			if len(image.RegistrySources.BlockedRegistries) > 0 {
				sources["blocked_registries"] = image.RegistrySources.BlockedRegistries
			}
			if len(image.RegistrySources.InsecureRegistries) > 0 {
				sources["insecure_registries"] = image.RegistrySources.InsecureRegistries
			}
			if len(sources) > 0 {
				result["registry_sources"] = sources
			}
		}
		if len(image.AllowedRegistriesForImport) > 0 {
			locations := make([]map[string]any, 0, len(image.AllowedRegistriesForImport))
			for _, location := range image.AllowedRegistriesForImport {
				locations = append(locations, map[string]any{
					"domain_name": location.DomainName,
					"insecure":    location.Insecure,
				})
			}
			result["allowed_registries_for_import"] = locations
		}
	}
	if len(cluster.Spec.RegistryAdditionalTrustedCA) > 0 {
		certificates := make(map[string]string, len(cluster.Spec.RegistryAdditionalTrustedCA))
		for hostname := range cluster.Spec.RegistryAdditionalTrustedCA {
			certificates[hostname] = "REDACTED"
		}
		result["additional_trusted_ca"] = certificates
	}
	return result
}

func registryConfigToString(cluster *v1alpha1.Cluster) string {
	config := registryConfigToMap(cluster)
	if len(config) == 0 {
		return ""
	}
	result := "Registry Configuration:\n"
	sources, _ := config["registry_sources"].(map[string]any)
	for _, field := range []struct{ key, label string }{
		{"allowed_registries", "Allowed Registries"},
		{"blocked_registries", "Blocked Registries"},
		{"insecure_registries", "Insecure Registries"},
	} {
		if registries, ok := sources[field.key].([]string); ok {
			result += fmt.Sprintf(" - %-25s%s\n", field.label+":", strings.Join(registries, ","))
		}
	}
	if locations, ok := config["allowed_registries_for_import"].([]map[string]any); ok {
		result += " - Allowed Registries for Import:\n"
		for _, location := range locations {
			result += fmt.Sprintf("    - Domain Name:          %s\n    - Insecure:             %t\n",
				location["domain_name"], location["insecure"])
		}
	}
	if certificates, ok := config["additional_trusted_ca"].(map[string]string); ok {
		result += " - Additional Trusted CA:\n"
		hostnames := make([]string, 0, len(certificates))
		for hostname := range certificates {
			hostnames = append(hostnames, hostname)
		}
		sort.Strings(hostnames)
		for _, hostname := range hostnames {
			result += fmt.Sprintf("    - %s: REDACTED\n", hostname)
		}
	}
	return result
}
