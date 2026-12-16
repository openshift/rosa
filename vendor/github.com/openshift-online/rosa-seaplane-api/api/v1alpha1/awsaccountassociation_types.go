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

// AWSAccountAssociationName is the single installer-role assignment in an account/environment.
const AWSAccountAssociationName = "installer"

// AWSAccountAssociationSpec contains the customer-selected installer-role setup.
// +seaplane:openapi:additional-properties=false
type AWSAccountAssociationSpec struct {
	// Prefix is prepended to the fixed -HCP-ROSA-Installer-Role suffix.
	// +seaplane:write-mode=immutable
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=40
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9_+=,.@-]+$`
	Prefix string `json:"prefix"`
	// Path is the IAM role path, starting and ending with /.
	// +seaplane:write-mode=immutable
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=512
	Path string `json:"path"`
	// ConfigurationRevision identifies the approved configuration used for AWS setup.
	// +seaplane:write-mode=immutable
	// +kubebuilder:validation:Pattern=`^[a-f0-9]{64}$`
	ConfigurationRevision string `json:"configurationRevision"`
}

// AWSAccountAssociationStatus contains server-derived ownership and role details.
// It does not represent provisioning or role-validation state.
type AWSAccountAssociationStatus struct {
	// AccountID is the AWS account established by gateway authentication.
	AccountID string `json:"accountId"`
	// EnvironmentID is the configured environment owning this association.
	EnvironmentID string `json:"environmentId"`
	// InstallerRoleARN is derived from the owning account, prefix, and IAM path.
	InstallerRoleARN string `json:"installerRoleArn"`
}

// +genclient
// +genclient:nonNamespaced
// +genclient:onlyVerbs=create
// +resourceName=aws-probe-role-association
// +bridge:resource-path=cloud_discovery/aws-probe-role-association
// +bridge:watch=disabled
// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Namespaced

// AWSAccountAssociation registers an installer role after client-side AWS setup.
// Storage remains in the environment-owned DynamoDB table, scoped by the verified account.
type AWSAccountAssociation struct {
	metav1.TypeMeta `json:",inline"`
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`
	Spec              AWSAccountAssociationSpec `json:"spec"`
	// +optional
	Status AWSAccountAssociationStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// AWSAccountAssociationList contains account associations.
type AWSAccountAssociationList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []AWSAccountAssociation `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &AWSAccountAssociation{}, &AWSAccountAssociationList{})
		return nil
	})
}
