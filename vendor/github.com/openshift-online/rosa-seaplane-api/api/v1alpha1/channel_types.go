package v1alpha1

import (
	"slices"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/version"
)

const ChannelNamespace = "seaplane-channels"

const PinVersionLabel = "seaplane.io/pin-version"

const (
	TargetedForUpgrade    = "TargetedForUpgrade"
	UpgradeSuccessful     = "UpgradeSuccessful"
	UpgradeSuccessfulSoak = "UpgradeSuccessfulSoak"
	ChannelSelectable     = "Selectable"
	ChannelCatalogReady   = "CatalogReady"
	ChannelListed         = "Listed"
	ChannelAllowed        = "Allowed"
)

// ChannelKey identifies a regional release stream by name. A Cluster selects
// the stream, whose default can change across reconciles.
func ChannelKey(name string) types.NamespacedName {
	return types.NamespacedName{Namespace: ChannelNamespace, Name: name}
}

// ChannelMinor parses stream names such as stable-4.20.
func ChannelMinor(name string) (group string, major, minor int, ok bool) {
	index := strings.LastIndexByte(name, '-')
	if index < 1 {
		return "", 0, 0, false
	}
	majorText, minorText, found := strings.Cut(name[index+1:], ".")
	major, majorErr := strconv.Atoi(majorText)
	minor, minorErr := strconv.Atoi(minorText)
	return name[:index], major, minor, found && majorErr == nil && minorErr == nil && major > 0 && minor >= 0
}

type ChannelRelease struct {
	Version string `json:"version"`
	Image   string `json:"image"`
}

// RegionalChannelReleases contains unambiguous payloads known to an enabled channel.
func RegionalChannelReleases(channels []Channel) map[string]ChannelRelease {
	releases := make(map[string]ChannelRelease)
	add := func(release ChannelRelease) {
		if release.Image == "" {
			return
		}
		if previous, found := releases[release.Version]; found && previous.Image != release.Image {
			release.Image = ""
		}
		releases[release.Version] = release
	}
	for i := range channels {
		channel := &channels[i]
		if !channel.DeletionTimestamp.IsZero() || channel.Disabled() {
			continue
		}
		for _, release := range channel.Status.Releases {
			add(release)
		}
		if release := channel.Status.Default; release != nil {
			add(*release)
		}
	}
	return releases
}

func (c *Channel) Disabled() bool {
	return meta.IsStatusConditionPresentAndEqual(c.Status.Conditions, ChannelListed, metav1.ConditionFalse) ||
		meta.IsStatusConditionPresentAndEqual(c.Status.Conditions, ChannelAllowed, metav1.ConditionFalse)
}

func (c *Channel) HasUsableDefault() bool {
	if c == nil || !c.DeletionTimestamp.IsZero() || c.Disabled() || c.Status.Default == nil {
		return false
	}
	release := c.Status.Default
	_, major, minor, ok := ChannelMinor(c.Name)
	parsed, err := version.ParseSemantic(release.Version)
	return ok && err == nil && parsed.Major() == uint(major) && parsed.Minor() == uint(minor) && release.Image != "" &&
		!slices.Contains(c.Status.ExcludedVersions, release.Version)
}

type ChannelSpec struct {
	// FeatureGates lists the account gates required to select the channel.
	// +optional
	FeatureGates []string `json:"featureGates,omitempty"`
	// MinVersion raises the default above the normal rollout offsets.
	// +optional
	MinVersion string `json:"minVersion,omitempty"`
	// +optional
	RequiredAcknowledgements []string `json:"requiredAcknowledgements,omitempty"`
	// +optional
	InstallsClosedDate *metav1.Time `json:"installsClosedDate,omitempty"`
	// +optional
	EOLDate *metav1.Time `json:"eolDate,omitempty"`
}

type ChannelStatus struct {
	// Default is the release currently offered for installs and upgrades.
	// +optional
	Default *ChannelRelease `json:"default,omitempty"`
	// Releases are known payloads, including explicit pin targets.
	// +optional
	Releases []ChannelRelease `json:"releases,omitempty"`
	// +optional
	ExcludedVersions []string `json:"excludedVersions,omitempty"`
	// ListedSince records when the catalog first observed each release in this channel.
	// +k8s:openapi-gen=false
	// +optional
	ListedSince map[string]metav1.Time `json:"listedSince,omitempty"`
	// Conditions report channel discovery and selectability.
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
	// +k8s:openapi-gen=false
	// +optional
	FloorUnavailable bool `json:"floorUnavailable,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced

// Channel is a Postgres-backed release stream owned by the regional operator.
type Channel struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitzero"`
	// +optional
	Spec ChannelSpec `json:"spec,omitzero"`
	// +optional
	Status ChannelStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

type ChannelList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Channel `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &Channel{}, &ChannelList{})
		return nil
	})
}
