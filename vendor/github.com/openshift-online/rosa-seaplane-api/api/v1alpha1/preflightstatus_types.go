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

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// PreflightCheckStatus is the latest public result for one preflight check.
type PreflightCheckStatus struct {
	// Name identifies the preflight check.
	Name string `json:"name"`

	// Result is True when the check passed, False when it failed, or Unknown
	// when the check could not be completed.
	// +kubebuilder:validation:Enum=True;False;Unknown
	Result metav1.ConditionStatus `json:"result"`

	// Reason is a machine-readable explanation of the result.
	Reason string `json:"reason"`

	// Message is a sanitized human-readable explanation of the result.
	// +optional
	Message string `json:"message,omitempty"`
}

// PreflightStatus contains the customer-visible aggregate condition and
// per-check results. Run and check timestamps and execution phase are internal
// to PreflightResource.
type PreflightStatus struct {
	// Condition summarizes the aggregate result of all applicable checks.
	Condition metav1.Condition `json:"condition"`

	// Checks contains the latest result for each applicable preflight check.
	// +optional
	Checks []PreflightCheckStatus `json:"checks,omitempty"`

	// InitialAdmissionGranted records that this target passed its one-time
	// initial ApplyDesire gate.
	// +optional
	InitialAdmissionGranted bool `json:"initialAdmissionGranted,omitempty"`
}
