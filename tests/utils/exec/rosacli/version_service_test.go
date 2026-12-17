// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package rosacli

import (
	"github.com/Masterminds/semver"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("FindBaseAndNearestBackwardMinorVersion", func() {
	It("prefers DEFAULT=yes when that version has a y-1 pair", func() {
		vl := &OpenShiftVersionTableList{
			OpenShiftVersions: []*OpenShiftVersionTableOutput{
				{Version: "5.0.0-ec.5", Default: "no"},
				{Version: "4.22.8", Default: "yes"},
				{Version: "4.21.5", Default: "no"},
			},
		}

		base, backward, err := vl.FindBaseAndNearestBackwardMinorVersion(1, true)

		Expect(err).ToNot(HaveOccurred())
		Expect(base.Version).To(Equal("4.22.8"))
		Expect(backward.Version).To(Equal("4.21.5"))
	})

	It("skips DEFAULT=yes without y-1 and picks the newest version that has a pair", func() {
		vl := &OpenShiftVersionTableList{
			OpenShiftVersions: []*OpenShiftVersionTableOutput{
				{Version: "5.0.0-ec.5", Default: "yes"},
				{Version: "4.22.8", Default: "no"},
				{Version: "4.21.5", Default: "no"},
			},
		}

		base, backward, err := vl.FindBaseAndNearestBackwardMinorVersion(1, true)

		Expect(err).ToNot(HaveOccurred())
		Expect(base.Version).To(Equal("4.22.8"))
		Expect(backward.Version).To(Equal("4.21.5"))
	})

	It("picks the newest version with a y-1 pair when no DEFAULT=yes exists", func() {
		vl := &OpenShiftVersionTableList{
			OpenShiftVersions: []*OpenShiftVersionTableOutput{
				{Version: "5.0.0-ec.5", Default: "no"},
				{Version: "4.22.8", Default: "no"},
				{Version: "4.21.5", Default: "no"},
			},
		}

		base, backward, err := vl.FindBaseAndNearestBackwardMinorVersion(1, true)

		Expect(err).ToNot(HaveOccurred())
		Expect(base.Version).To(Equal("4.22.8"))
		Expect(backward.Version).To(Equal("4.21.5"))
	})

	It("uses Sort fallback to pick newest pair from an ascending list", func() {
		vl := &OpenShiftVersionTableList{
			OpenShiftVersions: []*OpenShiftVersionTableOutput{
				{Version: "4.20.3", Default: "no"},
				{Version: "4.21.5", Default: "no"},
				{Version: "4.22.8", Default: "no"},
			},
		}

		base, backward, err := vl.FindBaseAndNearestBackwardMinorVersion(1, true)

		Expect(err).ToNot(HaveOccurred())
		Expect(base.Version).To(Equal("4.22.8"))
		Expect(backward.Version).To(Equal("4.21.5"))
	})

	It("returns nil when no y-1 pair exists", func() {
		vl := &OpenShiftVersionTableList{
			OpenShiftVersions: []*OpenShiftVersionTableOutput{
				{Version: "5.0.0-ec.5", Default: "no"},
				{Version: "5.0.0-ec.1", Default: "no"},
			},
		}

		base, backward, err := vl.FindBaseAndNearestBackwardMinorVersion(1, true)

		Expect(err).ToNot(HaveOccurred())
		Expect(base).To(BeNil())
		Expect(backward).To(BeNil())
	})

	It("returns nil results for a nil list", func() {
		var vl *OpenShiftVersionTableList

		base, backward, err := vl.FindBaseAndNearestBackwardMinorVersion(1, true)

		Expect(err).ToNot(HaveOccurred())
		Expect(base).To(BeNil())
		Expect(backward).To(BeNil())
	})

	It("returns nil results for an empty list", func() {
		vl := &OpenShiftVersionTableList{}

		base, backward, err := vl.FindBaseAndNearestBackwardMinorVersion(1, true)

		Expect(err).ToNot(HaveOccurred())
		Expect(base).To(BeNil())
		Expect(backward).To(BeNil())
	})

	It("propagates ErrInvalidSemVer when DEFAULT version is malformed", func() {
		vl := &OpenShiftVersionTableList{
			OpenShiftVersions: []*OpenShiftVersionTableOutput{
				{Version: "not-a-version", Default: "yes"},
				{Version: "4.21.5", Default: "no"},
			},
		}

		base, backward, err := vl.FindBaseAndNearestBackwardMinorVersion(1, true)

		Expect(err).To(MatchError(semver.ErrInvalidSemVer))
		Expect(base).To(BeNil())
		Expect(backward).To(BeNil())
	})

	It("propagates ErrInvalidSemVer when DEFAULT is valid but a sibling version is malformed", func() {
		vl := &OpenShiftVersionTableList{
			OpenShiftVersions: []*OpenShiftVersionTableOutput{
				{Version: "4.22.8", Default: "yes"},
				{Version: "not-a-version", Default: "no"},
				{Version: "4.21.5", Default: "no"},
			},
		}

		base, backward, err := vl.FindBaseAndNearestBackwardMinorVersion(1, true)

		Expect(err).To(MatchError(semver.ErrInvalidSemVer))
		Expect(base).To(BeNil())
		Expect(backward).To(BeNil())
	})

	It("propagates ErrInvalidSemVer from Sort during fallback", func() {
		vl := &OpenShiftVersionTableList{
			OpenShiftVersions: []*OpenShiftVersionTableOutput{
				{Version: "not-a-version", Default: "no"},
				{Version: "4.22.8", Default: "no"},
				{Version: "4.21.5", Default: "no"},
			},
		}

		base, backward, err := vl.FindBaseAndNearestBackwardMinorVersion(1, true)

		Expect(err).To(MatchError(semver.ErrInvalidSemVer))
		Expect(base).To(BeNil())
		Expect(backward).To(BeNil())
	})

	It("finds the y-2 pair when minorSub is 2", func() {
		vl := &OpenShiftVersionTableList{
			OpenShiftVersions: []*OpenShiftVersionTableOutput{
				{Version: "4.22.8", Default: "yes"},
				{Version: "4.21.5", Default: "no"},
				{Version: "4.20.3", Default: "no"},
			},
		}

		base, backward, err := vl.FindBaseAndNearestBackwardMinorVersion(2, true)

		Expect(err).ToNot(HaveOccurred())
		Expect(base.Version).To(Equal("4.22.8"))
		Expect(backward.Version).To(Equal("4.20.3"))
	})

	It("finds a backward minor with strict=false when exact y-1 is missing", func() {
		vl := &OpenShiftVersionTableList{
			OpenShiftVersions: []*OpenShiftVersionTableOutput{
				{Version: "4.22.8", Default: "yes"},
				{Version: "4.20.3", Default: "no"},
			},
		}

		base, backward, err := vl.FindBaseAndNearestBackwardMinorVersion(1, false)

		Expect(err).ToNot(HaveOccurred())
		Expect(base.Version).To(Equal("4.22.8"))
		Expect(backward.Version).To(Equal("4.20.3"))
	})

	It("requires an upgrade path when upgradable is true", func() {
		vl := &OpenShiftVersionTableList{
			OpenShiftVersions: []*OpenShiftVersionTableOutput{
				{Version: "4.22.8", Default: "yes"},
				{Version: "4.21.5", Default: "no"},
				{Version: "4.20.3", Default: "no", AvailableUpgrades: "4.22.8"},
			},
		}

		base, backward, err := vl.FindBaseAndNearestBackwardMinorVersion(1, false, true)

		Expect(err).ToNot(HaveOccurred())
		Expect(base.Version).To(Equal("4.22.8"))
		Expect(backward.Version).To(Equal("4.20.3"))
	})

	It("ignores upgrade path when upgradable is false", func() {
		vl := &OpenShiftVersionTableList{
			OpenShiftVersions: []*OpenShiftVersionTableOutput{
				{Version: "4.22.8", Default: "yes"},
				{Version: "4.21.5", Default: "no"},
				{Version: "4.20.3", Default: "no", AvailableUpgrades: "4.22.8"},
			},
		}

		base, backward, err := vl.FindBaseAndNearestBackwardMinorVersion(1, false)

		Expect(err).ToNot(HaveOccurred())
		Expect(base.Version).To(Equal("4.22.8"))
		Expect(backward.Version).To(Equal("4.21.5"))
	})
})

var _ = Describe("FindNearestBackwardUpgradePair", func() {
	It("picks the highest advertised target that is not above the cluster version", func() {
		vl := &OpenShiftVersionTableList{
			OpenShiftVersions: []*OpenShiftVersionTableOutput{
				{Version: "4.22.8"},
				{Version: "4.22.5", AvailableUpgrades: "4.22.6, 4.22.7, 4.22.8"},
			},
		}

		source, target, err := vl.FindNearestBackwardUpgradePair("4.22.8")

		Expect(err).ToNot(HaveOccurred())
		Expect(source.Version).To(Equal("4.22.5"))
		Expect(target).To(Equal("4.22.8"))
	})

	It("accepts a target equal to the cluster version", func() {
		vl := &OpenShiftVersionTableList{
			OpenShiftVersions: []*OpenShiftVersionTableOutput{
				{Version: "4.22.8"},
				{Version: "4.22.7", AvailableUpgrades: "4.22.8"},
			},
		}

		source, target, err := vl.FindNearestBackwardUpgradePair("4.22.8")

		Expect(err).ToNot(HaveOccurred())
		Expect(source.Version).To(Equal("4.22.7"))
		Expect(target).To(Equal("4.22.8"))
	})

	// The previous in-spec loop iterated backwards from the last entry and never
	// reached index 0, so an eligible target in the first position was missed.
	It("finds an eligible target held at index zero of the advertised list", func() {
		vl := &OpenShiftVersionTableList{
			OpenShiftVersions: []*OpenShiftVersionTableOutput{
				{Version: "4.22.8"},
				{Version: "4.22.5", AvailableUpgrades: "4.22.6"},
			},
		}

		source, target, err := vl.FindNearestBackwardUpgradePair("4.22.8")

		Expect(err).ToNot(HaveOccurred())
		Expect(source.Version).To(Equal("4.22.5"))
		Expect(target).To(Equal("4.22.6"))
	})

	It("does not assume the advertised upgrades are sorted", func() {
		vl := &OpenShiftVersionTableList{
			OpenShiftVersions: []*OpenShiftVersionTableOutput{
				{Version: "4.22.8"},
				{Version: "4.22.3", AvailableUpgrades: "4.22.7, 4.22.4, 4.22.6"},
			},
		}

		source, target, err := vl.FindNearestBackwardUpgradePair("4.22.8")

		Expect(err).ToNot(HaveOccurred())
		Expect(source.Version).To(Equal("4.22.3"))
		Expect(target).To(Equal("4.22.7"))
	})

	It("ignores advertised targets above the cluster version", func() {
		vl := &OpenShiftVersionTableList{
			OpenShiftVersions: []*OpenShiftVersionTableOutput{
				{Version: "4.22.4", AvailableUpgrades: "4.22.9, 4.22.5, 4.22.10"},
			},
		}

		source, target, err := vl.FindNearestBackwardUpgradePair("4.22.6")

		Expect(err).ToNot(HaveOccurred())
		Expect(source.Version).To(Equal("4.22.4"))
		Expect(target).To(Equal("4.22.5"))
	})

	// An advertised entry at or below the source is a downgrade, never a valid
	// node pool upgrade, so it must not be selected.
	It("ignores advertised targets that are not newer than the source", func() {
		vl := &OpenShiftVersionTableList{
			OpenShiftVersions: []*OpenShiftVersionTableOutput{
				{Version: "4.22.5", AvailableUpgrades: "4.22.9, 4.22.4, 4.22.5, 4.22.10"},
			},
		}

		source, target, err := vl.FindNearestBackwardUpgradePair("4.22.6")

		Expect(err).ToNot(HaveOccurred())
		Expect(source).To(BeNil())
		Expect(target).To(BeEmpty())
	})

	It("walks past a source whose only in-range target is a downgrade", func() {
		vl := &OpenShiftVersionTableList{
			OpenShiftVersions: []*OpenShiftVersionTableOutput{
				{Version: "4.22.8"},
				{Version: "4.22.7", AvailableUpgrades: "4.22.2"},
				{Version: "4.22.6", AvailableUpgrades: "4.22.8"},
			},
		}

		source, target, err := vl.FindNearestBackwardUpgradePair("4.22.8")

		Expect(err).ToNot(HaveOccurred())
		Expect(source.Version).To(Equal("4.22.6"))
		Expect(target).To(Equal("4.22.8"))
	})

	It("falls back to the next lower version when the nearest one advertises nothing usable", func() {
		vl := &OpenShiftVersionTableList{
			OpenShiftVersions: []*OpenShiftVersionTableOutput{
				{Version: "4.22.8"},
				{Version: "4.22.7", AvailableUpgrades: ""},
				{Version: "4.22.6", AvailableUpgrades: "4.22.9"},
				{Version: "4.22.5", AvailableUpgrades: "4.22.8"},
			},
		}

		source, target, err := vl.FindNearestBackwardUpgradePair("4.22.8")

		Expect(err).ToNot(HaveOccurred())
		Expect(source.Version).To(Equal("4.22.5"))
		Expect(target).To(Equal("4.22.8"))
	})

	It("returns no pair when no version below the cluster version exists", func() {
		vl := &OpenShiftVersionTableList{
			OpenShiftVersions: []*OpenShiftVersionTableOutput{
				{Version: "4.22.8", AvailableUpgrades: "4.22.9"},
				{Version: "4.22.9"},
			},
		}

		source, target, err := vl.FindNearestBackwardUpgradePair("4.22.8")

		Expect(err).ToNot(HaveOccurred())
		Expect(source).To(BeNil())
		Expect(target).To(BeEmpty())
	})

	It("returns no pair when every lower version advertises nothing usable", func() {
		vl := &OpenShiftVersionTableList{
			OpenShiftVersions: []*OpenShiftVersionTableOutput{
				{Version: "4.22.8"},
				{Version: "4.22.7", AvailableUpgrades: ""},
				{Version: "4.22.6", AvailableUpgrades: "4.22.9, 4.22.10"},
			},
		}

		source, target, err := vl.FindNearestBackwardUpgradePair("4.22.8")

		Expect(err).ToNot(HaveOccurred())
		Expect(source).To(BeNil())
		Expect(target).To(BeEmpty())
	})

	It("stays within the cluster major version", func() {
		vl := &OpenShiftVersionTableList{
			OpenShiftVersions: []*OpenShiftVersionTableOutput{
				{Version: "5.0.0"},
				{Version: "4.22.8", AvailableUpgrades: "4.22.9"},
			},
		}

		source, target, err := vl.FindNearestBackwardUpgradePair("5.0.0")

		Expect(err).ToNot(HaveOccurred())
		Expect(source).To(BeNil())
		Expect(target).To(BeEmpty())
	})

	It("propagates ErrInvalidSemVer when the cluster version is malformed", func() {
		vl := &OpenShiftVersionTableList{
			OpenShiftVersions: []*OpenShiftVersionTableOutput{
				{Version: "4.22.5", AvailableUpgrades: "4.22.8"},
			},
		}

		source, target, err := vl.FindNearestBackwardUpgradePair("not-a-version")

		Expect(err).To(MatchError(semver.ErrInvalidSemVer))
		Expect(source).To(BeNil())
		Expect(target).To(BeEmpty())
	})

	It("propagates ErrInvalidSemVer when a listed version is malformed", func() {
		vl := &OpenShiftVersionTableList{
			OpenShiftVersions: []*OpenShiftVersionTableOutput{
				{Version: "4.22.8"},
				{Version: "not-a-version", AvailableUpgrades: "4.22.8"},
			},
		}

		source, target, err := vl.FindNearestBackwardUpgradePair("4.22.8")

		Expect(err).To(MatchError(semver.ErrInvalidSemVer))
		Expect(source).To(BeNil())
		Expect(target).To(BeEmpty())
	})

	It("propagates ErrInvalidSemVer when an advertised upgrade is malformed", func() {
		vl := &OpenShiftVersionTableList{
			OpenShiftVersions: []*OpenShiftVersionTableOutput{
				{Version: "4.22.8"},
				{Version: "4.22.5", AvailableUpgrades: "not-a-version"},
			},
		}

		source, target, err := vl.FindNearestBackwardUpgradePair("4.22.8")

		Expect(err).To(MatchError(semver.ErrInvalidSemVer))
		Expect(source).To(BeNil())
		Expect(target).To(BeEmpty())
	})

	// The backward walk crosses minor boundaries, so on its own it can reach a
	// source the cluster would reject. Node pool creation refuses a version more
	// than two minor versions below the control plane, which is why the spec
	// applies that floor with FilterVersionsEqualOrHigherThan first.
	Context("with sources outside the node pool minor-version skew", func() {
		// 4.19.9 -> 4.20.1 satisfies both bounds of the pair search, but a 4.22.8
		// cluster rejects a 4.19.9 node pool.
		skewedList := func() *OpenShiftVersionTableList {
			return &OpenShiftVersionTableList{
				OpenShiftVersions: []*OpenShiftVersionTableOutput{
					{Version: "4.22.8"},
					{Version: "4.22.7"},
					{Version: "4.21.4"},
					{Version: "4.20.3"},
					{Version: "4.19.9", AvailableUpgrades: "4.20.1"},
				},
			}
		}

		It("reaches an out-of-skew source when the list is not filtered", func() {
			source, target, err := skewedList().FindNearestBackwardUpgradePair("4.22.8")

			Expect(err).ToNot(HaveOccurred())
			Expect(source).ToNot(BeNil())
			Expect(source.Version).To(Equal("4.19.9"))
			Expect(target).To(Equal("4.20.1"))
		})

		It("reports no pair once the cluster's minimum node pool version is applied", func() {
			compatible, err := skewedList().FilterVersionsEqualOrHigherThan("4.20.0")
			Expect(err).ToNot(HaveOccurred())

			source, target, err := compatible.FindNearestBackwardUpgradePair("4.22.8")

			Expect(err).ToNot(HaveOccurred())
			Expect(source).To(BeNil())
			Expect(target).To(BeEmpty())
		})

		It("keeps a nearer compatible source eligible", func() {
			vl := skewedList()
			vl.OpenShiftVersions[2].AvailableUpgrades = "4.22.8, 4.23.0"

			compatible, err := vl.FilterVersionsEqualOrHigherThan("4.20.0")
			Expect(err).ToNot(HaveOccurred())

			source, target, err := compatible.FindNearestBackwardUpgradePair("4.22.8")

			Expect(err).ToNot(HaveOccurred())
			Expect(source).ToNot(BeNil())
			Expect(source.Version).To(Equal("4.21.4"))
			Expect(target).To(Equal("4.22.8"))
		})
	})
})

var _ = Describe("FilterVersionsEqualOrHigherThan", func() {
	vl := &OpenShiftVersionTableList{
		OpenShiftVersions: []*OpenShiftVersionTableOutput{
			{Version: "4.22.8"},
			{Version: "4.21.4"},
			{Version: "4.20.0"},
			{Version: "4.19.9"},
		},
	}

	It("keeps the entries at or above the given version", func() {
		filtered, err := vl.FilterVersionsEqualOrHigherThan("4.20.0")

		Expect(err).ToNot(HaveOccurred())
		Expect(versionStrings(filtered)).To(Equal([]string{"4.22.8", "4.21.4", "4.20.0"}))
	})

	It("keeps every entry when the floor is below the whole list", func() {
		filtered, err := vl.FilterVersionsEqualOrHigherThan("4.10.0")

		Expect(err).ToNot(HaveOccurred())
		Expect(versionStrings(filtered)).To(Equal([]string{"4.22.8", "4.21.4", "4.20.0", "4.19.9"}))
	})

	It("returns an empty list when the floor is above the whole list", func() {
		filtered, err := vl.FilterVersionsEqualOrHigherThan("5.0.0")

		Expect(err).ToNot(HaveOccurred())
		Expect(filtered.Len()).To(Equal(0))
	})

	It("leaves the receiver untouched", func() {
		_, err := vl.FilterVersionsEqualOrHigherThan("5.0.0")

		Expect(err).ToNot(HaveOccurred())
		Expect(vl.Len()).To(Equal(4))
	})

	It("propagates ErrInvalidSemVer for a malformed floor", func() {
		filtered, err := vl.FilterVersionsEqualOrHigherThan("not-a-version")

		Expect(err).To(MatchError(semver.ErrInvalidSemVer))
		Expect(filtered).To(BeNil())
	})

	It("propagates ErrInvalidSemVer for a malformed listed version", func() {
		malformed := &OpenShiftVersionTableList{
			OpenShiftVersions: []*OpenShiftVersionTableOutput{
				{Version: "not-a-version"},
			},
		}

		filtered, err := malformed.FilterVersionsEqualOrHigherThan("4.20.0")

		Expect(err).To(MatchError(semver.ErrInvalidSemVer))
		Expect(filtered).To(BeNil())
	})
})

func versionStrings(vl *OpenShiftVersionTableList) []string {
	versions := []string{}
	for _, version := range vl.OpenShiftVersions {
		versions = append(versions, version.Version)
	}
	return versions
}

var _ = Describe("HighestAvailableUpgradeInRange", func() {
	floor := semver.MustParse("4.22.3")
	ceiling := semver.MustParse("4.22.8")

	It("returns an empty string for an empty list", func() {
		highest, err := HighestAvailableUpgradeInRange("", floor, ceiling)

		Expect(err).ToNot(HaveOccurred())
		Expect(highest).To(BeEmpty())
	})

	It("returns an empty string when every entry is above the ceiling", func() {
		highest, err := HighestAvailableUpgradeInRange("4.22.9, 4.22.10", floor, ceiling)

		Expect(err).ToNot(HaveOccurred())
		Expect(highest).To(BeEmpty())
	})

	It("returns an empty string when every entry is at or below the floor", func() {
		highest, err := HighestAvailableUpgradeInRange("4.22.1, 4.22.3", floor, ceiling)

		Expect(err).ToNot(HaveOccurred())
		Expect(highest).To(BeEmpty())
	})

	It("returns the highest in-range entry regardless of order", func() {
		highest, err := HighestAvailableUpgradeInRange("4.22.8, 4.22.4, 4.22.9, 4.22.6", floor, ceiling)

		Expect(err).ToNot(HaveOccurred())
		Expect(highest).To(Equal("4.22.8"))
	})

	It("treats the ceiling as inclusive and the floor as exclusive", func() {
		highest, err := HighestAvailableUpgradeInRange("4.22.3, 4.22.8", floor, ceiling)

		Expect(err).ToNot(HaveOccurred())
		Expect(highest).To(Equal("4.22.8"))
	})

	It("propagates ErrInvalidSemVer for a malformed entry", func() {
		highest, err := HighestAvailableUpgradeInRange("4.22.4, not-a-version", floor, ceiling)

		Expect(err).To(MatchError(semver.ErrInvalidSemVer))
		Expect(highest).To(BeEmpty())
	})
})

var _ = Describe("FilterVersionsSameMajor", func() {
	versionList := func(rawVersions ...string) *OpenShiftVersionTableList {
		versions := []*OpenShiftVersionTableOutput{}
		for _, rawVersion := range rawVersions {
			versions = append(versions, &OpenShiftVersionTableOutput{Version: rawVersion})
		}
		return &OpenShiftVersionTableList{OpenShiftVersions: versions}
	}

	rawVersions := func(versions *OpenShiftVersionTableList) []string {
		selected := []string{}
		for _, version := range versions.OpenShiftVersions {
			selected = append(selected, version.Version)
		}
		return selected
	}

	It("keeps every minor of the given major, in the order it was given", func() {
		filtered, err := versionList("5.0.4", "4.21.0", "4.20.3", "4.18.25").FilterVersionsSameMajor(4)

		Expect(err).ToNot(HaveOccurred())
		Expect(rawVersions(filtered)).To(Equal([]string{"4.21.0", "4.20.3", "4.18.25"}))
	})

	It("keeps a pre-release of the given major", func() {
		filtered, err := versionList("4.21.0-rc.1").FilterVersionsSameMajor(4)

		Expect(err).ToNot(HaveOccurred())
		Expect(rawVersions(filtered)).To(Equal([]string{"4.21.0-rc.1"}))
	})

	It("returns an empty list when no version matches", func() {
		filtered, err := versionList("5.0.4", "5.0.3").FilterVersionsSameMajor(4)

		Expect(err).ToNot(HaveOccurred())
		Expect(filtered.OpenShiftVersions).To(BeEmpty())
	})

	It("returns an empty list for an empty catalog", func() {
		filtered, err := versionList().FilterVersionsSameMajor(4)

		Expect(err).ToNot(HaveOccurred())
		Expect(filtered.OpenShiftVersions).To(BeEmpty())
	})

	It("fails when a listed version is not valid semver", func() {
		_, err := versionList("4.20.3", "not-a-version").FilterVersionsSameMajor(4)

		Expect(err).To(HaveOccurred())
	})
})
