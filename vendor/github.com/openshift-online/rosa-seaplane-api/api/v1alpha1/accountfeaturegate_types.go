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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// AccountFeatureSet identifies the baseline collection of feature gates for an account.
// Individual gates may be overridden in AccountFeatureGateSpec.FeatureGates when the
// registry permits that override.
// +kubebuilder:validation:Enum=Default;TechPreviewNoUpgrade;DevPreviewNoUpgrade
type AccountFeatureSet string

const (
	AccountFeatureSetDefault              AccountFeatureSet = "Default"
	AccountFeatureSetTechPreviewNoUpgrade AccountFeatureSet = "TechPreviewNoUpgrade"
	AccountFeatureSetDevPreviewNoUpgrade  AccountFeatureSet = "DevPreviewNoUpgrade"
)

// AccountFeatureGateSpec defines the feature-gate configuration for one account.
// An absent resource, or an omitted featureSet, resolves to Default.
type AccountFeatureGateSpec struct {
	// FeatureSet selects the baseline feature-gate set for the account.
	// +kubebuilder:default=Default
	// +optional
	FeatureSet AccountFeatureSet `json:"featureSet,omitempty"`

	// FeatureGates contains account-specific overrides of the selected feature set.
	// A value of true enables a gate and false disables it. An omitted gate uses the
	// value provided by FeatureSet.
	// Gate-name and feature-set override validation is performed by the effective
	// gate resolver against the feature-gate registry.
	// +optional
	FeatureGates map[string]bool `json:"featureGates,omitempty"`

	// AccountID is the AWS account that owns this configuration.
	// It is assigned by the platform from the authenticated account identity.
	// +k8s:openapi-gen=false
	// +seaplane:write-mode=service-set
	// +optional
	AccountID string `json:"accountId,omitempty"`
}

// AccountFeatureGateStatus reports the latest observed account feature-gate configuration.
type AccountFeatureGateStatus struct {
	// ObservedGeneration is the most recent generation processed by the platform.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions represent the latest validation or synchronization state.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +genclient
// The generated REST client is non-namespaced because the API derives the
// storage namespace from the authenticated account; the persisted CRD remains
// namespaced as account-<accountID>.
// +genclient:nonNamespaced
// +resourceName=account_feature_gates
// +bridge:watch=disabled
// +bridge:wait
// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Namespaced,shortName=afg
// +kubebuilder:subresource:status

// AccountFeatureGate is the feature-gate configuration for one AWS account.
// The resource is stored in namespace account-<accountID>. The canonical object
// name is "features"; the account ID is derived from the authenticated request
// and is also recorded in the seaplane.io/account-id label.
type AccountFeatureGate struct {
	metav1.TypeMeta `json:",inline"`

	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// +required
	Spec AccountFeatureGateSpec `json:"spec"`

	// +optional
	Status AccountFeatureGateStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// AccountFeatureGateList contains a list of AccountFeatureGate resources.
type AccountFeatureGateList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []AccountFeatureGate `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &AccountFeatureGate{}, &AccountFeatureGateList{})
		return nil
	})
}
