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

// OperatorRoleKind distinguishes the role types clients create for a
// Seaplane HCP cluster. OperatorRole entries carry OIDC trust subjects
// (web-identity); WorkerRole is the worker node instance role, trusted by
// EC2 and paired with an instance profile.
// +kubebuilder:validation:Enum=OperatorRole;WorkerRole
type OperatorRoleKind string

const (
	OperatorRoleKindOperatorRole OperatorRoleKind = "OperatorRole"
	OperatorRoleKindWorker       OperatorRoleKind = "WorkerRole"
)

// OperatorRoleSpec defines a single operator role (or worker instance role)
// that clients create for a Seaplane HCP cluster. This is the canonical
// definition served by the discovery endpoint — not a per-store customer
// resource. The permission content is AWS-managed (ROSA* policies); the
// endpoint serves ARN references and trust subjects only.
type OperatorRoleSpec struct {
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

	// Kind identifies the role kind: OperatorRole (OIDC web-identity trust)
	// or WorkerRole (EC2 trust, instance profile created alongside).
	// +required
	Kind OperatorRoleKind `json:"kind"`
}

// OperatorRoleDiscoverySpec is the spec of the discovery object. It carries
// the versioned definition set for rosa/tf/capa clients behind Cedar.
type OperatorRoleDiscoverySpec struct {
	// Version is the semver revision of the definition set served by this
	// deployment (e.g. "0.3.1"). Clients use it for drift detection
	// (definition_version tag) and to decide whether to reconcile.
	// +required
	Version string `json:"version"`

	// Roles is the ordered list of operator role definitions.
	// +required
	Roles []OperatorRoleSpec `json:"roles"`
}

// OperatorRoleDiscoveryStatus is reserved for future validation conditions.
// Currently always empty; kept for kube-like shape and future drift signals.
type OperatorRoleDiscoveryStatus struct {
	// Conditions represent the latest validation state of the discovery data.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +genclient
// +genclient:nonNamespaced
// +resourceName=operator_role_discovery
// +bridge:resource-path=seaplane_discovery/role_policy_mapping
// +bridge:watch=disabled
// +bridge:wait
// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Cluster,shortName=ord

// OperatorRoleDiscovery is a cluster-scoped singleton that exposes the
// canonical V2 operator role-to-managed-policy mapping. There is exactly
// one, named "operator-roles", shared across all accounts (operator roles
// are common). It carries no customer
// state; it is synthesized from the embedded definition
// set. No write verbs are exposed. Single Cedar-gated endpoint for rosa/tf/capa.
type OperatorRoleDiscovery struct {
	metav1.TypeMeta `json:",inline"`

	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// +required
	Spec OperatorRoleDiscoverySpec `json:"spec"`

	// +optional
	Status OperatorRoleDiscoveryStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// OperatorRoleDiscoveryList contains a list of OperatorRoleDiscovery objects.
// Only used for codegen completeness; the API exposes exactly one.
type OperatorRoleDiscoveryList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []OperatorRoleDiscovery `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &OperatorRoleDiscovery{}, &OperatorRoleDiscoveryList{})
		return nil
	})
}


