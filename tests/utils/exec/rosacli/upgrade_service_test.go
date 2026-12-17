// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package rosacli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Y-stream upgrade discovery helpers", func() {
	It("selects the first next-minor upgrade from list output", func() {
		upgradeVersionList := UpgradeVersionList{
			UpgradeVersions: []UpgradeVersion{
				{Version: "4.19.14"},
				{Version: "4.19.17"},
				{Version: "4.20.0"},
				{Version: "4.20.3"},
			},
		}

		upgradingVersion, err := upgradeVersionList.FindNextMinorUpgrade("4.19.12")

		Expect(err).ToNot(HaveOccurred())
		Expect(upgradingVersion).To(Equal("4.20.0"))
	})

	It("prefers the recommended entry among same-minor candidates", func() {
		upgradeVersionList := UpgradeVersionList{
			UpgradeVersions: []UpgradeVersion{
				{Version: "4.20.0", Notes: ""},
				{Version: "4.20.3", Notes: "recommended"},
				{Version: "4.20.5", Notes: ""},
			},
		}

		upgradingVersion, err := upgradeVersionList.FindNextMinorUpgrade("4.19.12")

		Expect(err).ToNot(HaveOccurred())
		Expect(upgradingVersion).To(Equal("4.20.3"))
	})

	It("falls back to first same-minor candidate when none is recommended", func() {
		upgradeVersionList := UpgradeVersionList{
			UpgradeVersions: []UpgradeVersion{
				{Version: "4.19.14", Notes: ""},
				{Version: "4.20.0", Notes: ""},
				{Version: "4.20.3", Notes: ""},
			},
		}

		upgradingVersion, err := upgradeVersionList.FindNextMinorUpgrade("4.19.12")

		Expect(err).ToNot(HaveOccurred())
		Expect(upgradingVersion).To(Equal("4.20.0"))
	})

	It("fails when the cluster version cannot be parsed", func() {
		upgradeVersionList := UpgradeVersionList{
			UpgradeVersions: []UpgradeVersion{{Version: "4.20.0"}},
		}

		_, err := upgradeVersionList.FindNextMinorUpgrade("y-1")

		Expect(err).To(MatchError(ContainSubstring("failed to parse cluster version")))
	})

	It("fails when an upgrade version cannot be parsed", func() {
		upgradeVersionList := UpgradeVersionList{
			UpgradeVersions: []UpgradeVersion{{Version: "not-a-version"}},
		}

		_, err := upgradeVersionList.FindNextMinorUpgrade("4.19.12")

		Expect(err).To(MatchError(ContainSubstring("failed to parse upgrade version")))
	})

	It("waits until a next-minor target appears", func() {
		callCount := 0
		preparation := &YStreamUpgradePreparation{
			ClusterVersion: "4.19.12",
			CurrentChannel: "stable-4.19",
			DesiredChannel: "stable-4.20",
		}

		upgradingVersion, _, err := waitForAvailableYStreamUpgrade(
			testClusterID,
			preparation,
			time.Nanosecond,
			time.Millisecond,
			func() (bytes.Buffer, UpgradeVersionList, error) {
				callCount++
				if callCount == 1 {
					return *bytes.NewBufferString("VERSION\n4.19.14\n"), UpgradeVersionList{
						UpgradeVersions: []UpgradeVersion{{Version: "4.19.14"}},
					}, nil
				}

				return *bytes.NewBufferString("VERSION\n4.20.0\n"), UpgradeVersionList{
					UpgradeVersions: []UpgradeVersion{{Version: "4.20.0"}},
				}, nil
			},
		)

		Expect(err).ToNot(HaveOccurred())
		Expect(upgradingVersion).To(Equal("4.20.0"))
		Expect(callCount).To(Equal(2))
	})

	It("uses default poll values when interval and timeout are non-positive", func() {
		callCount := 0
		preparation := &YStreamUpgradePreparation{
			ClusterVersion: "4.19.12",
			CurrentChannel: "stable-4.19",
			DesiredChannel: "stable-4.20",
		}

		upgradingVersion, _, err := waitForAvailableYStreamUpgrade(
			testClusterID,
			preparation,
			0,
			0,
			func() (bytes.Buffer, UpgradeVersionList, error) {
				callCount++
				return *bytes.NewBufferString("VERSION\n4.20.0\n"), UpgradeVersionList{
					UpgradeVersions: []UpgradeVersion{{Version: "4.20.0"}},
				}, nil
			},
		)

		Expect(err).ToNot(HaveOccurred())
		Expect(upgradingVersion).To(Equal("4.20.0"))
		Expect(callCount).To(Equal(1))
	})

	It("returns a detailed timeout when no next-minor target appears", func() {
		preparation := &YStreamUpgradePreparation{
			ClusterVersion: "4.19.12",
			CurrentChannel: "",
			DesiredChannel: "stable-4.20",
		}

		_, _, err := waitForAvailableYStreamUpgrade(
			testClusterID,
			preparation,
			time.Nanosecond,
			time.Nanosecond,
			func() (bytes.Buffer, UpgradeVersionList, error) {
				return *bytes.NewBufferString("VERSION\n4.19.14  recommended\n"), UpgradeVersionList{
					UpgradeVersions: []UpgradeVersion{{Version: "4.19.14"}},
				}, nil
			},
		)

		Expect(err).To(MatchError(ContainSubstring("timeout after")))
		Expect(err).To(MatchError(ContainSubstring("cluster 1234abcd")))
		Expect(err).To(MatchError(ContainSubstring("version=4.19.12")))
		Expect(err).To(MatchError(ContainSubstring(`desired channel="stable-4.20"`)))
		Expect(err).To(MatchError(ContainSubstring("context deadline exceeded")))
		Expect(err).To(MatchError(ContainSubstring("4.19.14")))
	})

	It("includes the last fetch error in the timeout details", func() {
		preparation := &YStreamUpgradePreparation{
			ClusterVersion: "4.19.12",
			CurrentChannel: "stable-4.19",
			DesiredChannel: "stable-4.20",
		}

		_, _, err := waitForAvailableYStreamUpgrade(
			testClusterID,
			preparation,
			time.Nanosecond,
			time.Nanosecond,
			func() (bytes.Buffer, UpgradeVersionList, error) {
				return bytes.Buffer{}, UpgradeVersionList{}, fmt.Errorf("boom")
			},
		)

		Expect(err).To(MatchError(ContainSubstring("last error: boom")))
	})

	It("fails when cluster ID is empty", func() {
		_, _, err := waitForAvailableYStreamUpgrade(
			"",
			&YStreamUpgradePreparation{ClusterVersion: "4.19.12"},
			time.Millisecond,
			time.Millisecond,
			func() (bytes.Buffer, UpgradeVersionList, error) {
				return bytes.Buffer{}, UpgradeVersionList{}, nil
			},
		)

		Expect(err).To(MatchError(ContainSubstring("cluster ID is required")))
	})

	It("fails when preparation is nil", func() {
		_, _, err := waitForAvailableYStreamUpgrade(
			testClusterID,
			nil,
			time.Millisecond,
			time.Millisecond,
			func() (bytes.Buffer, UpgradeVersionList, error) {
				return bytes.Buffer{}, UpgradeVersionList{}, nil
			},
		)

		Expect(err).To(MatchError(ContainSubstring("y-stream upgrade preparation is required")))
	})
})

var _ = Describe("Upgrade scheduling retry helpers", func() {
	updateInProgressErr := fmt.Errorf("exit status 1: ERR: failed to schedule upgrade for cluster '%s': "+
		"status is 400, identifier is '400', code is 'CLUSTERS-MGMT-400': "+
		"An update is already in progress and the details are in the Progressing condition", testClusterID)

	It("returns immediately when the upgrade is scheduled on the first attempt", func() {
		callCount := 0

		output, err := upgradeRetryingWhileUpdateInProgress(
			time.Nanosecond,
			time.Second,
			func() (bytes.Buffer, error) {
				callCount++
				return *bytes.NewBufferString("Upgrade successfully scheduled for cluster"), nil
			},
		)

		Expect(err).ToNot(HaveOccurred())
		Expect(output.String()).To(ContainSubstring("Upgrade successfully scheduled for cluster"))
		Expect(callCount).To(Equal(1))
	})

	It("retries while the cluster update is still in progress", func() {
		callCount := 0

		output, err := upgradeRetryingWhileUpdateInProgress(
			time.Nanosecond,
			time.Second,
			func() (bytes.Buffer, error) {
				callCount++
				if callCount < 3 {
					return *bytes.NewBufferString(updateInProgressErr.Error()), updateInProgressErr
				}
				return *bytes.NewBufferString("Upgrade successfully scheduled for cluster"), nil
			},
		)

		Expect(err).ToNot(HaveOccurred())
		Expect(output.String()).To(ContainSubstring("Upgrade successfully scheduled for cluster"))
		Expect(callCount).To(Equal(3))
	})

	It("detects the in-progress message in the command output", func() {
		callCount := 0

		_, err := upgradeRetryingWhileUpdateInProgress(
			time.Nanosecond,
			time.Second,
			func() (bytes.Buffer, error) {
				callCount++
				if callCount == 1 {
					return *bytes.NewBufferString(updateInProgressErr.Error()), fmt.Errorf("exit status 1")
				}
				return bytes.Buffer{}, nil
			},
		)

		Expect(err).ToNot(HaveOccurred())
		Expect(callCount).To(Equal(2))
	})

	It("does not retry unrelated errors", func() {
		callCount := 0

		output, err := upgradeRetryingWhileUpdateInProgress(
			time.Nanosecond,
			time.Second,
			func() (bytes.Buffer, error) {
				callCount++
				return *bytes.NewBufferString("There is already a scheduled upgrade"), fmt.Errorf("boom")
			},
		)

		Expect(err).To(MatchError("boom"))
		Expect(output.String()).To(ContainSubstring("There is already a scheduled upgrade"))
		Expect(callCount).To(Equal(1))
	})

	It("uses the default retry timeout when interval and timeout are non-positive", func() {
		_, err := upgradeRetryingWhileUpdateInProgress(
			0,
			0,
			func() (bytes.Buffer, error) {
				return *bytes.NewBufferString(updateInProgressErr.Error()), updateInProgressErr
			},
		)

		Expect(err).To(MatchError(ContainSubstring(
			fmt.Sprintf("timeout after %s", defaultUpdateInProgressRetryTimeout))))
	})

	It("returns a detailed timeout that wraps the last error when the cluster update never finishes", func() {
		_, err := upgradeRetryingWhileUpdateInProgress(
			time.Millisecond,
			5*time.Millisecond,
			func() (bytes.Buffer, error) {
				return *bytes.NewBufferString(updateInProgressErr.Error()), updateInProgressErr
			},
		)

		Expect(err).To(MatchError(ContainSubstring("timeout after 5ms")))
		Expect(err).To(MatchError(ContainSubstring("context deadline exceeded")))
		Expect(err).To(MatchError(ContainSubstring(updateInProgressMessage)))
		Expect(errors.Is(err, updateInProgressErr)).To(BeTrue())
		Expect(errors.Is(err, context.DeadlineExceeded)).To(BeTrue())
	})
})

var _ = Describe("Advertised upgrade target expectations", func() {
	Describe("ExpectedRecommendedUpgrades", func() {
		It("requires the newest patch of the current minor when only z-streams are advertised", func() {
			requiredRecommended, allowedRecommended, err := ExpectedRecommendedUpgrades("5.0.3", []string{"5.0.4"})

			Expect(err).ToNot(HaveOccurred())
			Expect(requiredRecommended).To(Equal("5.0.4"))
			Expect(allowedRecommended).To(Equal([]string{"5.0.4"}))
		})

		It("requires the newest target when only next-minor targets are advertised", func() {
			requiredRecommended, allowedRecommended, err := ExpectedRecommendedUpgrades(
				"4.19.12",
				[]string{"4.20.0", "4.20.3"},
			)

			Expect(err).ToNot(HaveOccurred())
			Expect(requiredRecommended).To(Equal("4.20.3"))
			Expect(allowedRecommended).To(Equal([]string{"4.20.3"}))
		})

		It("also allows the newest target of the current minor", func() {
			requiredRecommended, allowedRecommended, err := ExpectedRecommendedUpgrades(
				"4.19.12",
				[]string{"4.19.14", "4.19.17", "4.20.0", "4.20.3"},
			)

			Expect(err).ToNot(HaveOccurred())
			Expect(requiredRecommended).To(Equal("4.20.3"))
			Expect(allowedRecommended).To(Equal([]string{"4.20.3", "4.19.17"}))
		})

		It("does not trust the advertised order", func() {
			requiredRecommended, allowedRecommended, err := ExpectedRecommendedUpgrades(
				"4.19.12",
				[]string{"4.20.3", "4.19.17", "4.20.0", "4.19.14"},
			)

			Expect(err).ToNot(HaveOccurred())
			Expect(requiredRecommended).To(Equal("4.20.3"))
			Expect(allowedRecommended).To(Equal([]string{"4.20.3", "4.19.17"}))
		})

		It("does not allow a target of the current minor that is older than the cluster", func() {
			requiredRecommended, allowedRecommended, err := ExpectedRecommendedUpgrades(
				"4.19.12",
				[]string{"4.19.10", "4.20.3"},
			)

			Expect(err).ToNot(HaveOccurred())
			Expect(requiredRecommended).To(Equal("4.20.3"))
			Expect(allowedRecommended).To(Equal([]string{"4.20.3"}))
		})

		It("keeps a pre-release older than its released version", func() {
			requiredRecommended, allowedRecommended, err := ExpectedRecommendedUpgrades(
				"4.19.12",
				[]string{"4.19.14", "4.19.14-rc.1"},
			)

			Expect(err).ToNot(HaveOccurred())
			Expect(requiredRecommended).To(Equal("4.19.14"))
			Expect(allowedRecommended).To(Equal([]string{"4.19.14"}))
		})

		It("allows the newest stable target of the current minor, not a newer pre-release", func() {
			requiredRecommended, allowedRecommended, err := ExpectedRecommendedUpgrades(
				"4.19.12",
				[]string{"4.19.14", "4.19.15-rc.1", "4.20.3"},
			)

			Expect(err).ToNot(HaveOccurred())
			Expect(requiredRecommended).To(Equal("4.20.3"))
			Expect(allowedRecommended).To(Equal([]string{"4.20.3", "4.19.14"}))
		})

		It("ignores blank entries and surrounding spaces", func() {
			requiredRecommended, allowedRecommended, err := ExpectedRecommendedUpgrades(
				" 5.0.3 ",
				[]string{"", "5.0.4", "  "},
			)

			Expect(err).ToNot(HaveOccurred())
			Expect(requiredRecommended).To(Equal("5.0.4"))
			Expect(allowedRecommended).To(Equal([]string{"5.0.4"}))
		})

		It("expects nothing when no target is advertised", func() {
			requiredRecommended, allowedRecommended, err := ExpectedRecommendedUpgrades("5.0.3", nil)

			Expect(err).ToNot(HaveOccurred())
			Expect(requiredRecommended).To(BeEmpty())
			Expect(allowedRecommended).To(Equal([]string{}))
		})

		It("fails when the cluster version cannot be parsed", func() {
			requiredRecommended, allowedRecommended, err := ExpectedRecommendedUpgrades("latest", []string{"5.0.4"})

			Expect(err).To(MatchError(ContainSubstring(`failed to parse cluster version "latest"`)))
			Expect(requiredRecommended).To(BeEmpty())
			Expect(allowedRecommended).To(BeNil())
		})

		It("fails when an advertised target cannot be parsed", func() {
			requiredRecommended, allowedRecommended, err := ExpectedRecommendedUpgrades(
				"5.0.3",
				[]string{"not-a-version"},
			)

			Expect(err).To(MatchError(ContainSubstring(`failed to parse upgrade version "not-a-version"`)))
			Expect(requiredRecommended).To(BeEmpty())
			Expect(allowedRecommended).To(BeNil())
		})
	})

	Describe("UpgradeVersionList", func() {
		listedUpgrades := func() UpgradeVersionList {
			return UpgradeVersionList{
				UpgradeVersions: []UpgradeVersion{
					{Version: "5.0.4", Notes: "recommended - scheduled for 2026-12-08 20:17 UTC"},
					{Version: "5.0.3", Notes: ""},
					{Version: "", Notes: ""},
				},
			}
		}

		It("returns the listed versions and drops blank rows", func() {
			Expect(listedUpgrades().Versions()).To(Equal([]string{"5.0.4", "5.0.3"}))
		})

		It("returns an empty version list when nothing was listed", func() {
			Expect(UpgradeVersionList{}.Versions()).To(Equal([]string{}))
		})

		It("detects the recommended marker next to scheduling information", func() {
			Expect(listedUpgrades().IsRecommended("5.0.4")).To(BeTrue())
		})

		It("does not report a listed version without the marker as recommended", func() {
			Expect(listedUpgrades().IsRecommended("5.0.3")).To(BeFalse())
		})

		It("does not report an unlisted version as recommended", func() {
			Expect(listedUpgrades().IsRecommended("5.0.5")).To(BeFalse())
		})

		It("matches the marker regardless of case", func() {
			recommendedList := UpgradeVersionList{
				UpgradeVersions: []UpgradeVersion{{Version: "5.0.4", Notes: "Recommended"}},
			}

			Expect(recommendedList.IsRecommended("5.0.4")).To(BeTrue())
		})

		It("returns only the recommended versions", func() {
			Expect(listedUpgrades().RecommendedVersions()).To(Equal([]string{"5.0.4"}))
		})

		It("returns an empty recommended list when no version carries the marker", func() {
			Expect(UpgradeVersionList{
				UpgradeVersions: []UpgradeVersion{{Version: "5.0.4", Notes: ""}},
			}.RecommendedVersions()).To(Equal([]string{}))
		})
	})

	Describe("DescribedUpgradeVersions", func() {
		It("returns the version of every described upgrade policy", func() {
			describeOutput := `
ID:                                upgrade-policy-1
Cluster ID:                        test-cluster-id
Schedule Type:                     manual
Next Run:                          2026-12-08 20:17 UTC
Upgrade State:                     scheduled
State Message:                     Upgrade scheduled

Version:                           5.0.4

ID:                                upgrade-policy-2
Cluster ID:                        test-cluster-id
Upgrade State:                     scheduled

Version:                           5.0.5
`

			Expect(DescribedUpgradeVersions(describeOutput)).To(Equal([]string{"5.0.4", "5.0.5"}))
		})

		It("returns nothing when no described policy has a version yet", func() {
			describeOutput := `
ID:                                upgrade-policy-1
Cluster ID:                        test-cluster-id
Schedule Type:                     automatic
Upgrade State:                     pending
State Message:                     Upgrade policy defined, pending scheduling
`

			Expect(DescribedUpgradeVersions(describeOutput)).To(Equal([]string{}))
		})

		It("returns nothing when no upgrade is scheduled", func() {
			Expect(DescribedUpgradeVersions("INFO: No scheduled upgrades for cluster 'test-cluster-id'")).
				To(Equal([]string{}))
		})
	})
})

var _ = Describe("Z-stream upgrade discovery helpers", func() {
	Describe("FindZStreamUpgrade", func() {
		It("prefers the recommended target inside the cluster minor", func() {
			upgradeVersionList := UpgradeVersionList{
				UpgradeVersions: []UpgradeVersion{
					{Version: "4.19.14", Notes: ""},
					{Version: "4.19.17", Notes: "recommended"},
					{Version: "4.19.19", Notes: ""},
				},
			}

			upgradingVersion, err := upgradeVersionList.FindZStreamUpgrade("4.19.12")

			Expect(err).ToNot(HaveOccurred())
			Expect(upgradingVersion).To(Equal("4.19.17"))
		})

		It("falls back to the first eligible target when none is recommended", func() {
			upgradeVersionList := UpgradeVersionList{
				UpgradeVersions: []UpgradeVersion{
					{Version: "4.19.14", Notes: ""},
					{Version: "4.19.17", Notes: ""},
				},
			}

			upgradingVersion, err := upgradeVersionList.FindZStreamUpgrade("4.19.12")

			Expect(err).ToNot(HaveOccurred())
			Expect(upgradingVersion).To(Equal("4.19.14"))
		})

		It("takes the printed order, not the lowest eligible patch", func() {
			upgradeVersionList := UpgradeVersionList{
				UpgradeVersions: []UpgradeVersion{
					{Version: "4.19.19", Notes: ""},
					{Version: "4.19.14", Notes: ""},
				},
			}

			upgradingVersion, err := upgradeVersionList.FindZStreamUpgrade("4.19.12")

			Expect(err).ToNot(HaveOccurred())
			Expect(upgradingVersion).To(Equal("4.19.19"))
		})

		It("orders a pre-release below the release it precedes", func() {
			upgradeVersionList := UpgradeVersionList{
				UpgradeVersions: []UpgradeVersion{{Version: "4.19.14"}},
			}

			upgradingVersion, err := upgradeVersionList.FindZStreamUpgrade("4.19.14-rc.1")

			Expect(err).ToNot(HaveOccurred())
			Expect(upgradingVersion).To(Equal("4.19.14"))
		})

		It("does not offer a pre-release of the version the cluster already runs", func() {
			upgradeVersionList := UpgradeVersionList{
				UpgradeVersions: []UpgradeVersion{{Version: "4.19.14-rc.1"}},
			}

			_, err := upgradeVersionList.FindZStreamUpgrade("4.19.14")

			Expect(err).To(MatchError(ContainSubstring("no z-stream upgrade target is advertised")))
		})

		It("ignores a recommended target that is not a patch upgrade of the cluster minor", func() {
			upgradeVersionList := UpgradeVersionList{
				UpgradeVersions: []UpgradeVersion{
					{Version: "4.20.3", Notes: "recommended"},
					{Version: "4.19.17", Notes: ""},
				},
			}

			upgradingVersion, err := upgradeVersionList.FindZStreamUpgrade("4.19.12")

			Expect(err).ToNot(HaveOccurred())
			Expect(upgradingVersion).To(Equal("4.19.17"))
		})

		It("reads the recommended marker next to scheduling information", func() {
			upgradeVersionList := UpgradeVersionList{
				UpgradeVersions: []UpgradeVersion{
					{Version: "4.19.14", Notes: ""},
					{Version: "4.19.17", Notes: "recommended - scheduled for 2026-12-17 09:00 UTC"},
				},
			}

			upgradingVersion, err := upgradeVersionList.FindZStreamUpgrade("4.19.12")

			Expect(err).ToNot(HaveOccurred())
			Expect(upgradingVersion).To(Equal("4.19.17"))
		})

		It("skips the version the cluster already runs and every older patch", func() {
			upgradeVersionList := UpgradeVersionList{
				UpgradeVersions: []UpgradeVersion{
					{Version: "4.19.10", Notes: ""},
					{Version: "4.19.12", Notes: "recommended"},
					{Version: "4.19.13", Notes: ""},
				},
			}

			upgradingVersion, err := upgradeVersionList.FindZStreamUpgrade("4.19.12")

			Expect(err).ToNot(HaveOccurred())
			Expect(upgradingVersion).To(Equal("4.19.13"))
		})

		It("skips targets of another minor", func() {
			upgradeVersionList := UpgradeVersionList{
				UpgradeVersions: []UpgradeVersion{
					{Version: "4.18.20", Notes: ""},
					{Version: "4.20.0", Notes: ""},
				},
			}

			_, err := upgradeVersionList.FindZStreamUpgrade("4.19.12")

			Expect(err).To(MatchError(ContainSubstring("no z-stream upgrade target is advertised")))
		})

		It("skips targets of another major", func() {
			upgradeVersionList := UpgradeVersionList{
				UpgradeVersions: []UpgradeVersion{{Version: "5.19.14", Notes: "recommended"}},
			}

			_, err := upgradeVersionList.FindZStreamUpgrade("4.19.12")

			Expect(err).To(MatchError(ContainSubstring("no z-stream upgrade target is advertised")))
		})

		It("reports the advertised targets when none of them is eligible", func() {
			upgradeVersionList := UpgradeVersionList{
				UpgradeVersions: []UpgradeVersion{{Version: "4.20.0", Notes: ""}},
			}

			_, err := upgradeVersionList.FindZStreamUpgrade("4.19.12")

			Expect(err).To(MatchError(ContainSubstring("4.19.12")))
			Expect(err).To(MatchError(ContainSubstring("[4.20.0]")))
		})

		It("fails when no upgrade target is advertised at all", func() {
			_, err := UpgradeVersionList{}.FindZStreamUpgrade("4.19.12")

			Expect(err).To(MatchError(ContainSubstring("no z-stream upgrade target is advertised")))
		})

		It("ignores blank rows and surrounding spaces", func() {
			upgradeVersionList := UpgradeVersionList{
				UpgradeVersions: []UpgradeVersion{
					{Version: "   "},
					{Version: " 4.19.14 ", Notes: ""},
				},
			}

			upgradingVersion, err := upgradeVersionList.FindZStreamUpgrade(" 4.19.12 ")

			Expect(err).ToNot(HaveOccurred())
			Expect(upgradingVersion).To(Equal("4.19.14"))
		})

		It("fails when the cluster version cannot be parsed", func() {
			upgradeVersionList := UpgradeVersionList{
				UpgradeVersions: []UpgradeVersion{{Version: "4.19.14"}},
			}

			_, err := upgradeVersionList.FindZStreamUpgrade("z-1")

			Expect(err).To(MatchError(ContainSubstring("failed to parse cluster version")))
		})

		It("fails when an advertised target cannot be parsed", func() {
			upgradeVersionList := UpgradeVersionList{
				UpgradeVersions: []UpgradeVersion{{Version: "not-a-version"}},
			}

			_, err := upgradeVersionList.FindZStreamUpgrade("4.19.12")

			Expect(err).To(MatchError(ContainSubstring("failed to parse upgrade version")))
		})
	})

	Describe("IsCancellableUpgradeState", func() {
		It("reports an upgrade that has not started yet as cancellable", func() {
			Expect(IsCancellableUpgradeState("pending")).To(BeTrue())
			Expect(IsCancellableUpgradeState("scheduled")).To(BeTrue())
		})

		It("reports an upgrade that is no longer waiting to run as not cancellable", func() {
			Expect(IsCancellableUpgradeState("started")).To(BeFalse())
			Expect(IsCancellableUpgradeState("delayed")).To(BeFalse())
			Expect(IsCancellableUpgradeState("completed")).To(BeFalse())
			Expect(IsCancellableUpgradeState("failed")).To(BeFalse())
			Expect(IsCancellableUpgradeState("cancelled")).To(BeFalse())
		})

		It("reads the state regardless of case and surrounding spaces", func() {
			Expect(IsCancellableUpgradeState("  Scheduled ")).To(BeTrue())
		})

		It("reports a missing state as not cancellable", func() {
			Expect(IsCancellableUpgradeState("")).To(BeFalse())
		})
	})
})
