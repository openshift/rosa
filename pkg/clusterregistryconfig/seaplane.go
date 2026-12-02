// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package clusterregistryconfig

import (
	"encoding/json"
	"fmt"
	"sort"

	v1alpha1 "github.com/openshift-online/rosa-seaplane-api/api/v1alpha1/public"

	"github.com/openshift/rosa/pkg/input"
	"github.com/openshift/rosa/pkg/ocm"
)

// SeaplaneRegistryConfig contains encoded values for explicitly supplied registry
// settings. Nil fields are omitted; empty arrays and null clear settings.
type SeaplaneRegistryConfig struct {
	AllowedRegistries          json.RawMessage
	BlockedRegistries          json.RawMessage
	InsecureRegistries         json.RawMessage
	AllowedRegistriesForImport json.RawMessage
	AdditionalTrustedCA        json.RawMessage
}

// SeaplaneRegistryConfigChanges identifies explicitly changed registry options.
// Cobra flag inspection remains in command packages.
type SeaplaneRegistryConfigChanges struct {
	AllowedRegistries          bool
	BlockedRegistries          bool
	InsecureRegistries         bool
	AllowedRegistriesForImport bool
	AdditionalTrustedCA        bool
	PlatformAllowlist          bool
}

func (c SeaplaneRegistryConfigChanges) any() bool {
	return c.AllowedRegistries || c.BlockedRegistries || c.InsecureRegistries ||
		c.AllowedRegistriesForImport || c.AdditionalTrustedCA || c.PlatformAllowlist
}

// BuildSeaplaneRegistryConfig converts the existing ROSA registry arguments to
// Platform API inputs. Product validation belongs to the API.
func BuildSeaplaneRegistryConfig(args *ClusterRegistryConfigArgs,
	changes SeaplaneRegistryConfigChanges) (*SeaplaneRegistryConfig, error) {
	if args == nil || !changes.any() {
		return nil, nil
	}
	if changes.PlatformAllowlist {
		return nil, fmt.Errorf("--%s is not supported for Platform API clusters", platformAllowlistFlag)
	}
	config := &SeaplaneRegistryConfig{}
	lists := map[string][]string{}
	for _, field := range []struct {
		name    string
		changed bool
		values  []string
		target  *json.RawMessage
	}{
		{allowedRegistriesFlag, changes.AllowedRegistries, args.allowedRegistries, &config.AllowedRegistries},
		{blockedRegistriesFlag, changes.BlockedRegistries, args.blockedRegistries, &config.BlockedRegistries},
		{insecureRegistriesFlag, changes.InsecureRegistries, args.insecureRegistries, &config.InsecureRegistries},
	} {
		if !field.changed {
			continue
		}
		values := field.values
		if len(values) == 0 || (len(values) == 1 && isRegistryConfigRemoval(values[0])) {
			values = []string{}
		}
		lists[field.name] = values
		encoded, err := json.Marshal(values)
		if err != nil {
			return nil, fmt.Errorf("failed to encode --%s: %w", field.name, err)
		}
		*field.target = encoded
	}
	if len(lists[allowedRegistriesFlag]) > 0 && len(lists[blockedRegistriesFlag]) > 0 {
		return nil, fmt.Errorf("allowed registries and blocked registries are mutually exclusive fields")
	}
	if changes.AllowedRegistriesForImport {
		value := args.allowedRegistriesForImport
		if isRegistryConfigRemoval(value) {
			value = ""
		}
		registries, err := ocm.BuildAllowedRegistriesForImport(value)
		if err != nil {
			return nil, fmt.Errorf("expected valid allowed registries for import values: %w", err)
		}
		names := make([]string, 0, len(registries))
		for name := range registries {
			names = append(names, name)
		}
		sort.Strings(names)
		locations := make([]v1alpha1.RegistryLocation, 0, len(names))
		for _, name := range names {
			locations = append(locations, v1alpha1.RegistryLocation{DomainName: name, Insecure: registries[name]})
		}
		config.AllowedRegistriesForImport, err = json.Marshal(locations)
		if err != nil {
			return nil, fmt.Errorf("failed to encode registry locations: %w", err)
		}
	}
	if changes.AdditionalTrustedCA {
		var certificates map[string]string
		if !isRegistryConfigRemoval(args.additionalTrustedCa) {
			var err error
			certificates, err = BuildAdditionalTrustedCAFromInputFile(args.additionalTrustedCa)
			if err != nil {
				return nil, fmt.Errorf("failed to read registry additional trusted CA file: %w", err)
			}
		}
		// The pinned API merges map keys on update. An empty object cannot clear
		// an existing map, whereas JSON null resets the map before validation.
		if len(certificates) == 0 {
			certificates = nil
		}
		encoded, err := json.Marshal(certificates)
		if err != nil {
			return nil, fmt.Errorf("failed to encode registry additional trusted CA: %w", err)
		}
		config.AdditionalTrustedCA = encoded
	}
	return config, nil
}

func isRegistryConfigRemoval(value string) bool {
	return value == "" || value == input.DoubleQuotesToRemove
}

// ImagePatch returns only the image fields explicitly supplied by the caller.
func (c *SeaplaneRegistryConfig) ImagePatch() map[string]any {
	image := map[string]any{}
	sources := map[string]any{}
	if c.AllowedRegistries != nil {
		sources["allowedRegistries"] = c.AllowedRegistries
	}
	if c.BlockedRegistries != nil {
		sources["blockedRegistries"] = c.BlockedRegistries
	}
	if c.InsecureRegistries != nil {
		sources["insecureRegistries"] = c.InsecureRegistries
	}
	if len(sources) > 0 {
		image["registrySources"] = sources
	}
	if c.AllowedRegistriesForImport != nil {
		image["allowedRegistriesForImport"] = c.AllowedRegistriesForImport
	}
	return image
}
