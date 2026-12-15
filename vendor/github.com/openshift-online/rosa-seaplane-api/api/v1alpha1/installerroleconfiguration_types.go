/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package v1alpha1

import (
	"k8s.io/apimachinery/pkg/runtime"
)

// InstallerRoleConfiguration is the approved, account-specific installer-role setup.
type InstallerRoleConfiguration struct {
	// +kubebuilder:validation:Pattern=`^[0-9]{12}$`
	AccountID     string `json:"accountId"`
	EnvironmentID string `json:"environmentId"`
	// ExternalID is the verified owning AWS account ID.
	ExternalID                string `json:"externalId"`
	JumpRoleARN               string `json:"jumpRoleArn"`
	InstallerManagedPolicyARN string `json:"installerManagedPolicyArn"`
	// TrustPolicy is the initial trust document or required trust to merge into a shared role.
	// +kubebuilder:pruning:PreserveUnknownFields
	// +kubebuilder:validation:Schemaless
	// +kubebuilder:validation:Type=object
	// +seaplane:openapi:additional-properties=true
	TrustPolicy runtime.RawExtension `json:"trustPolicy"`
	// RequiredTags are shared management/access markers, not exclusive environment ownership.
	RequiredTags map[string]string `json:"requiredTags"`
	// ConfigurationRevision must be copied into the association spec after AWS setup.
	// +kubebuilder:validation:Pattern=`^[a-f0-9]{64}$`
	ConfigurationRevision string `json:"configurationRevision"`
}
