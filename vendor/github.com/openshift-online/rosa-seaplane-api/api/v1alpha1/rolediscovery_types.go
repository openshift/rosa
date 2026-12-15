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

// RoleKind distinguishes the role types clients create for a Seaplane HCP
// cluster. OperatorRole entries carry OIDC trust subjects (web-identity);
// WorkerRole is trusted by EC2, while InstallerRole carries account setup.
// +kubebuilder:validation:Enum=OperatorRole;WorkerRole;InstallerRole
type RoleKind string

const (
	RoleKindOperatorRole RoleKind = "OperatorRole"
	RoleKindWorker       RoleKind = "WorkerRole"
	RoleKindInstaller    RoleKind = "InstallerRole"
)

// RoleSpec defines a role that clients create for a Seaplane HCP cluster.
// Operator and worker role entries describe AWS-managed policies and trust
// subjects. The installer-role entry carries account-specific setup.
type RoleSpec struct {
	// Name is the role name suffix appended to the user-chosen prefix,
	// e.g. "<prefix>-ingress".
	// +required
	Name string `json:"name"`

	// ServiceAccounts are the OIDC trust subjects
	// ("system:serviceaccount:<namespace>:<name>"). Empty for the worker
	// role, which uses an EC2 service trust.
	// +optional
	ServiceAccounts []string `json:"serviceAccounts,omitempty"`

	// ManagedPolicyArns lists AWS-managed policy ARNs for this role, e.g.
	// "arn:aws:iam::aws:policy/service-role/ROSAIngressOperatorPolicy".
	// +optional
	ManagedPolicyArns []string `json:"managedPolicyArns,omitempty"`

	// Description is a human-readable summary of the role's purpose.
	// +optional
	Description string `json:"description,omitempty"`

	// Kind identifies the role's purpose.
	// +required
	Kind RoleKind `json:"kind"`

	// InstallerRole contains the approved setup for an installer-role entry.
	// It is omitted from all other role kinds.
	// +optional
	InstallerRole *InstallerRoleConfiguration `json:"installerRole,omitempty"`
}

// RoleDiscoverySpec is the spec of the discovery object. It carries the
// versioned role definitions for rosa/tf/capa clients behind Cedar.
type RoleDiscoverySpec struct {
	// Version is the semver revision of the definition set served by this
	// deployment (e.g. "0.3.1"). Clients use it for drift detection
	// (definition_version tag) and to decide whether to reconcile.
	// +required
	Version string `json:"version"`

	// Roles is the ordered list of role definitions available to clients.
	// +required
	Roles []RoleSpec `json:"roles"`
}

// RoleDiscoveryStatus is reserved for future validation conditions.
// Currently always empty; kept for kube-like shape and future drift signals.
type RoleDiscoveryStatus struct {
	// Conditions represent the latest validation state of the discovery data.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +genclient
// +genclient:nonNamespaced
// +genclient:onlyVerbs=list
// +resourceName=role_discovery
// +bridge:resource-path=seaplane_discovery/role_policy_mapping
// +bridge:watch=disabled
// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Cluster,shortName=rd

// RoleDiscovery is a cluster-scoped singleton that exposes the
// versioned role definitions, including account-specific installer-role setup,
// through the Cedar-gated role-policy-mapping endpoint.
type RoleDiscovery struct {
	metav1.TypeMeta `json:",inline"`

	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// +required
	Spec RoleDiscoverySpec `json:"spec"`

	// +optional
	Status RoleDiscoveryStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// RoleDiscoveryList contains a list of RoleDiscovery objects.
// Only used for codegen completeness; the API exposes exactly one.
type RoleDiscoveryList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []RoleDiscovery `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &RoleDiscovery{}, &RoleDiscoveryList{})
		return nil
	})
}
