// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package rosacli

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"k8s.io/apimachinery/pkg/util/wait"

	"github.com/Masterminds/semver"

	"github.com/openshift/rosa/tests/utils/constants"
	"github.com/openshift/rosa/tests/utils/helper"
	"github.com/openshift/rosa/tests/utils/log"
)

const (
	defaultYStreamPollInterval = time.Second
	defaultYStreamPollTimeout  = time.Second

	defaultUpdateInProgressRetryInterval = time.Second
	defaultUpdateInProgressRetryTimeout  = time.Second

	// updateInProgressMessage is returned by OCM when an upgrade cannot be scheduled because
	// the cluster still reports an update in its Progressing condition.
	updateInProgressMessage = "An update is already in progress"
)

type UpgradeService interface {
	ResourcesCleaner

	ListUpgrades(flags ...string) (bytes.Buffer, error)
	ReflectUpgradeVersionList(result bytes.Buffer) (upgradeVersionList UpgradeVersionList, err error)
	DescribeUpgrade(clusterID string, flags ...string) (bytes.Buffer, error)
	ReflectUpgradeDescription(result bytes.Buffer) (*UpgradeDescription, error)
	DescribeUpgradeAndReflect(clusterID string) (*UpgradeDescription, error)
	DeleteUpgrade(flags ...string) (bytes.Buffer, error)
	Upgrade(flags ...string) (bytes.Buffer, error)
	UpgradeRetryingWhileUpdateInProgress(
		waitInterval time.Duration,
		waitTimeout time.Duration,
		flags ...string,
	) (bytes.Buffer, error)

	WaitForUpgradeToState(clusterID string, state string, timeout int) error
	WaitForAvailableYStreamUpgrade(
		clusterID string,
		preparation *YStreamUpgradePreparation,
		waitInterval time.Duration,
		waitTimeout time.Duration,
	) (string, UpgradeVersionList, error)
}

type upgradeService struct {
	ResourcesService
}

func NewUpgradeService(client *Client) UpgradeService {
	return &upgradeService{
		ResourcesService: ResourcesService{
			client: client,
		},
	}
}

// Struct for the 'rosa describe upgrade' output
type UpgradeDescription struct {
	ID                         string `yaml:"ID,omitempty"`
	ClusterID                  string `yaml:"Cluster ID,omitempty"`
	NextRun                    string `yaml:"Next Run,omitempty"`
	Version                    string `yaml:"Version,omitempty"`
	UpgradeState               string `yaml:"Upgrade State,omitempty"`
	StateMesage                string `yaml:"State Message,omitempty"`
	ScheduleType               string `yaml:"Schedule Type,omitempty"`
	ScheduleAt                 string `yaml:"Schedule At,omitempty"`
	EnableMinorVersionUpgrades string `yaml:"Enable minor version upgrades,omitempty"`
}

// Struct of `rosa list upgrade`
type UpgradeVersion struct {
	Version string `json:"VERSION,omitempty"`
	Notes   string `json:"NOTES,omitempty"`
}
type UpgradeVersionList struct {
	UpgradeVersions []UpgradeVersion `json:"UpgradeVersions,omitempty"`
}

func (u UpgradeVersionList) FindNextMinorUpgrade(clusterVersion string) (string, error) {
	_, clusterMinor, _, err := helper.ParseVersion(clusterVersion)
	if err != nil {
		return "", fmt.Errorf("failed to parse cluster version %q: %w", clusterVersion, err)
	}

	var fallback string
	for _, upgradeVersion := range u.UpgradeVersions {
		version := strings.TrimSpace(upgradeVersion.Version)
		if version == "" {
			continue
		}

		_, upgradeMinor, _, err := helper.ParseVersion(version)
		if err != nil {
			return "", fmt.Errorf("failed to parse upgrade version %q: %w", version, err)
		}

		if upgradeMinor != clusterMinor+1 {
			continue
		}

		if u.IsRecommended(version) {
			return version, nil
		}
		if fallback == "" {
			fallback = version
		}
	}

	return fallback, nil
}

// FindZStreamUpgrade returns the patch upgrade target to use for a cluster
// running clusterVersion. Only the targets 'rosa list upgrades' advertised for
// the cluster are considered, so the result is always a target the cluster can
// actually be upgraded to. An eligible target shares the cluster's major and
// minor version and is strictly newer, which keeps the selection a patch upgrade
// and never a reschedule of the version already running or a move to another
// minor. Ordering is read with semver, like ExpectedRecommendedUpgrades, so a
// pre-release is ordered below the release it precedes instead of comparing
// equal to it.
//
// A recommended eligible target wins; otherwise the first eligible target in the
// order the command printed is taken, the same way FindNextMinorUpgrade breaks
// ties. Having no eligible target is an error rather than an empty result: a
// cluster offered no patch target cannot demonstrate patch upgrade coverage, so
// the caller has to fail on it instead of carrying on with no target.
func (u UpgradeVersionList) FindZStreamUpgrade(clusterVersion string) (string, error) {
	clusterVersion = strings.TrimSpace(clusterVersion)
	clusterSemVer, err := semver.NewVersion(clusterVersion)
	if err != nil {
		return "", fmt.Errorf("failed to parse cluster version %q: %w", clusterVersion, err)
	}

	var fallback string
	for _, upgradeVersion := range u.UpgradeVersions {
		version := strings.TrimSpace(upgradeVersion.Version)
		if version == "" {
			continue
		}

		upgradeSemVer, parseErr := semver.NewVersion(version)
		if parseErr != nil {
			return "", fmt.Errorf("failed to parse upgrade version %q: %w", version, parseErr)
		}

		if upgradeSemVer.Major() != clusterSemVer.Major() ||
			upgradeSemVer.Minor() != clusterSemVer.Minor() ||
			!upgradeSemVer.GreaterThan(clusterSemVer) {
			continue
		}

		if u.IsRecommended(version) {
			return version, nil
		}
		if fallback == "" {
			fallback = version
		}
	}

	if fallback == "" {
		return "", fmt.Errorf(
			"no z-stream upgrade target is advertised for cluster version %q; advertised targets: %v",
			clusterVersion,
			u.Versions(),
		)
	}

	return fallback, nil
}

// Versions returns the versions listed by 'rosa list upgrades', in the order the
// command printed them. Rows the table parser produced for a blank line inside
// the table are dropped.
func (u UpgradeVersionList) Versions() []string {
	versions := []string{}
	for _, upgradeVersion := range u.UpgradeVersions {
		version := strings.TrimSpace(upgradeVersion.Version)
		if version == "" {
			continue
		}
		versions = append(versions, version)
	}
	return versions
}

// IsRecommended reports whether `version` is listed by 'rosa list upgrades' with
// notes marking it as recommended. The notes can carry scheduling information
// alongside the marker, as in "recommended - scheduled for ...", so the marker is
// matched as a substring the way FindNextMinorUpgrade matches it.
func (u UpgradeVersionList) IsRecommended(version string) bool {
	wanted := strings.TrimSpace(version)
	for _, upgradeVersion := range u.UpgradeVersions {
		if strings.TrimSpace(upgradeVersion.Version) != wanted {
			continue
		}
		if strings.Contains(strings.ToLower(upgradeVersion.Notes), "recommended") {
			return true
		}
	}
	return false
}

// RecommendedVersions returns the versions 'rosa list upgrades' marked as
// recommended, in the order the command printed them.
func (u UpgradeVersionList) RecommendedVersions() []string {
	recommendedVersions := []string{}
	for _, version := range u.Versions() {
		if u.IsRecommended(version) {
			recommendedVersions = append(recommendedVersions, version)
		}
	}
	return recommendedVersions
}

// ExpectedRecommendedUpgrades describes which of the targets advertised for a
// cluster running `clusterVersion` may carry the recommended marker in
// 'rosa list upgrades' output. Both results are derived from the targets OCM
// advertises for the cluster, so the expectation never depends on the profile
// the cluster was created from.
//
// `requiredRecommended` is the newest advertised target. The command sorts the
// advertised targets in descending order and always marks the first row, so that
// target carries the marker whenever any target is advertised.
// `allowedRecommended` additionally holds the newest advertised *stable* target
// inside the cluster's current minor, which the command may mark as well; it is
// the complete set of versions allowed to carry the marker, and it starts with
// `requiredRecommended`.
//
// Pre-release targets are skipped when picking the in-minor target, and targets
// no newer than the cluster are too, because the command reads patch levels with
// strconv.Atoi starting from the cluster's own patch level: a pre-release patch
// such as "15-rc" does not parse, so the command passes over it and marks the
// newest stable patch instead. Including a pre-release here would hide the stable
// target the command does mark and fail the caller on correct output. Pre-release
// targets are still listed, and they can still be `requiredRecommended` when one
// is the newest advertised target overall.
//
// The in-minor target is allowed rather than required because the command only
// marks it when it parses as a plain patch level.
//
// Ordering here uses semver while the command sorts with hashicorp/go-version;
// the two agree on the version strings OCM advertises. An empty advertised list
// yields an empty result rather than an error, so callers can assert the
// no-upgrades case separately, while a version that is not valid semver is
// reported as an error instead of being skipped.
func ExpectedRecommendedUpgrades(clusterVersion string, availableUpgrades []string) (
	requiredRecommended string, allowedRecommended []string, err error) {
	clusterVersion = strings.TrimSpace(clusterVersion)
	clusterSemVer, err := semver.NewVersion(clusterVersion)
	if err != nil {
		return "", nil, fmt.Errorf("failed to parse cluster version %q: %w", clusterVersion, err)
	}

	var highestInMinor string
	var highestSemVer, highestInMinorSemVer *semver.Version
	for _, availableUpgrade := range availableUpgrades {
		upgrade := strings.TrimSpace(availableUpgrade)
		if upgrade == "" {
			continue
		}

		upgradeSemVer, parseErr := semver.NewVersion(upgrade)
		if parseErr != nil {
			return "", nil, fmt.Errorf("failed to parse upgrade version %q: %w", upgrade, parseErr)
		}

		if highestSemVer == nil || upgradeSemVer.GreaterThan(highestSemVer) {
			requiredRecommended, highestSemVer = upgrade, upgradeSemVer
		}

		if !upgradeSemVer.GreaterThan(clusterSemVer) ||
			upgradeSemVer.Major() != clusterSemVer.Major() ||
			upgradeSemVer.Minor() != clusterSemVer.Minor() ||
			upgradeSemVer.Prerelease() != "" {
			continue
		}
		if highestInMinorSemVer == nil || upgradeSemVer.GreaterThan(highestInMinorSemVer) {
			highestInMinor, highestInMinorSemVer = upgrade, upgradeSemVer
		}
	}

	allowedRecommended = []string{}
	if requiredRecommended != "" {
		allowedRecommended = append(allowedRecommended, requiredRecommended)
	}
	if highestInMinor != "" && highestInMinor != requiredRecommended {
		allowedRecommended = append(allowedRecommended, highestInMinor)
	}
	return requiredRecommended, allowedRecommended, nil
}

// cancellableUpgradeStates are the upgrade policy states an upgrade can still be
// cancelled from, because no upgrade has started running from the policy yet.
// constants.Pending is the policy state for "defined but not scheduled yet"; it
// shares its value with the cluster state of the same name. The remaining policy
// states describe an upgrade that started, is running late, finished, failed or
// was already cancelled, and none of those is cancelled by cleanup.
var cancellableUpgradeStates = []string{constants.Pending, constants.Scheduled}

// IsCancellableUpgradeState reports whether an upgrade policy in state is still
// waiting to run and can therefore be cancelled. Cleanup uses it so that an
// upgrade a failed run left scheduled is removed, while an upgrade that already
// started or finished is left alone: cancelling it is rejected, which would turn
// the cleanup of a run that behaved correctly into a failure.
func IsCancellableUpgradeState(state string) bool {
	return slices.Contains(cancellableUpgradeStates, strings.ToLower(strings.TrimSpace(state)))
}

// describedUpgradeVersion matches the version line of an upgrade block printed by
// 'rosa describe upgrade', which prints one block per upgrade policy.
var describedUpgradeVersion = regexp.MustCompile(`(?m)^Version:\s+(\S+)\s*$`)

// DescribedUpgradeVersions returns the versions reported by 'rosa describe upgrade'
// output. The command prints one block per upgrade policy and omits the version of
// a policy that has none yet, so the result holds one entry per versioned policy
// and is empty when nothing versioned is scheduled.
func DescribedUpgradeVersions(describeOutput string) []string {
	versions := []string{}
	for _, match := range describedUpgradeVersion.FindAllStringSubmatch(describeOutput, -1) {
		versions = append(versions, match[1])
	}
	return versions
}

func (u *upgradeService) ListUpgrades(flags ...string) (bytes.Buffer, error) {
	describe := u.client.Runner.
		Cmd("list", "upgrade").
		CmdFlags(flags...)
	return describe.Run()
}

func (u *upgradeService) ReflectUpgradeVersionList(
	result bytes.Buffer,
) (upgradeVersionList UpgradeVersionList, err error) {
	upgradeVersionList = UpgradeVersionList{}
	theMap := u.client.Parser.TableData.Input(result).Parse().Output()
	for _, upgradeVersionItem := range theMap {
		upgradeVersion := &UpgradeVersion{}
		err = MapStructure(upgradeVersionItem, upgradeVersion)
		if err != nil {
			return
		}
		upgradeVersionList.UpgradeVersions = append(upgradeVersionList.UpgradeVersions, *upgradeVersion)
	}
	return upgradeVersionList, err
}
func (u *upgradeService) DescribeUpgrade(clusterID string, flags ...string) (bytes.Buffer, error) {
	combflags := append([]string{"-c", clusterID}, flags...)
	describe := u.client.Runner.
		Cmd("describe", "upgrade").
		CmdFlags(combflags...)
	return describe.Run()
}

func (u *upgradeService) DescribeUpgradeAndReflect(clusterID string) (res *UpgradeDescription, err error) {
	output, err := u.DescribeUpgrade(clusterID)
	if err != nil {
		return nil, err
	}
	return u.ReflectUpgradeDescription(output)
}

func (u *upgradeService) ReflectUpgradeDescription(result bytes.Buffer) (res *UpgradeDescription, err error) {
	var data []byte
	res = new(UpgradeDescription)
	theMap, err := u.client.
		Parser.
		TextData.
		Input(result).
		Parse().
		YamlToMap()
	if err != nil {
		return
	}
	data, err = yaml.Marshal(&theMap)
	if err != nil {
		return
	}
	err = yaml.Unmarshal(data, res)
	return res, err
}

func (u *upgradeService) DeleteUpgrade(flags ...string) (bytes.Buffer, error) {
	DeleteUpgrade := u.client.Runner.
		Cmd("delete", "upgrade").
		CmdFlags(flags...)
	return DeleteUpgrade.Run()
}

func (u *upgradeService) Upgrade(flags ...string) (bytes.Buffer, error) {
	upgrade := u.client.Runner.
		Cmd("upgrade", "cluster").
		CmdFlags(flags...)
	return upgrade.Run()
}

// pollUntilDone calls done immediately and then every waitInterval until it returns true or
// waitTimeout elapses. Non-positive values fall back to the given defaults. It returns the
// effective timeout so callers can report it.
func pollUntilDone(
	waitInterval time.Duration,
	waitTimeout time.Duration,
	defaultInterval time.Duration,
	defaultTimeout time.Duration,
	done func() bool,
) (time.Duration, error) {
	if waitInterval <= 0 {
		waitInterval = defaultInterval
	}
	if waitTimeout <= 0 {
		waitTimeout = defaultTimeout
	}

	ctx, cancel := context.WithTimeout(context.Background(), waitTimeout)
	defer cancel()

	return waitTimeout, wait.PollUntilContextCancel(ctx, waitInterval, true,
		func(ctx context.Context) (bool, error) {
			return done(), nil
		},
	)
}

func isUpdateInProgressError(output bytes.Buffer, err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), updateInProgressMessage) ||
		strings.Contains(output.String(), updateInProgressMessage)
}

// upgradeRetryingWhileUpdateInProgress retries run while OCM rejects the upgrade because
// the cluster still reports an update in progress. Any other error is returned immediately.
func upgradeRetryingWhileUpdateInProgress(
	waitInterval time.Duration,
	waitTimeout time.Duration,
	run func() (bytes.Buffer, error),
) (bytes.Buffer, error) {
	var lastOutput bytes.Buffer
	var lastErr error

	effectiveTimeout, pollErr := pollUntilDone(
		waitInterval,
		waitTimeout,
		defaultUpdateInProgressRetryInterval,
		defaultUpdateInProgressRetryTimeout,
		func() bool {
			lastOutput, lastErr = run()
			if isUpdateInProgressError(lastOutput, lastErr) {
				log.Logger.Infof("Cluster update is still in progress. Retrying the upgrade command")
				return false
			}
			return true
		},
	)

	if pollErr == nil {
		return lastOutput, lastErr
	}

	return lastOutput, fmt.Errorf(
		"timeout after %s waiting for the in-progress cluster update to finish before upgrading: "+
			"%w: last error: %w",
		effectiveTimeout,
		pollErr,
		lastErr,
	)
}

func (u *upgradeService) UpgradeRetryingWhileUpdateInProgress(
	waitInterval time.Duration,
	waitTimeout time.Duration,
	flags ...string,
) (bytes.Buffer, error) {
	return upgradeRetryingWhileUpdateInProgress(
		waitInterval,
		waitTimeout,
		func() (bytes.Buffer, error) {
			return u.Upgrade(flags...)
		},
	)
}

func waitForAvailableYStreamUpgrade(
	clusterID string,
	preparation *YStreamUpgradePreparation,
	waitInterval time.Duration,
	waitTimeout time.Duration,
	fetch func() (bytes.Buffer, UpgradeVersionList, error),
) (string, UpgradeVersionList, error) {
	if strings.TrimSpace(clusterID) == "" {
		return "", UpgradeVersionList{}, fmt.Errorf(
			"cluster ID is required when waiting for y-stream upgrade targets")
	}
	if preparation == nil {
		return "", UpgradeVersionList{}, fmt.Errorf(
			"y-stream upgrade preparation is required for cluster %s", clusterID)
	}

	var lastOutput bytes.Buffer
	var lastList UpgradeVersionList
	var lastErr error
	var result string

	effectiveTimeout, pollErr := pollUntilDone(
		waitInterval,
		waitTimeout,
		defaultYStreamPollInterval,
		defaultYStreamPollTimeout,
		func() bool {
			output, upgradeVersionList, err := fetch()
			lastOutput = output
			lastList = upgradeVersionList
			if err != nil {
				lastErr = err
				return false
			}
			upgradingVersion, findErr := upgradeVersionList.FindNextMinorUpgrade(
				preparation.ClusterVersion)
			if findErr != nil {
				lastErr = findErr
				return false
			}
			lastErr = nil
			result = upgradingVersion
			return upgradingVersion != ""
		},
	)

	if pollErr == nil {
		return result, lastList, nil
	}

	timeoutErr := fmt.Errorf(
		"timeout after %s waiting for y-stream upgrade target for cluster %s "+
			"(version=%s, current channel=%q, desired channel=%q): %w",
		effectiveTimeout,
		clusterID,
		preparation.ClusterVersion,
		preparation.CurrentChannel,
		preparation.DesiredChannel,
		pollErr,
	)
	if lastErr != nil {
		return "", lastList, fmt.Errorf(
			"%w: last error: %v; last list output:\n%s",
			timeoutErr,
			lastErr,
			lastOutput.String(),
		)
	}

	return "", lastList, fmt.Errorf(
		"%w: no next-minor upgrade target found; last list output:\n%s",
		timeoutErr,
		lastOutput.String(),
	)
}

func (u *upgradeService) WaitForAvailableYStreamUpgrade(
	clusterID string,
	preparation *YStreamUpgradePreparation,
	waitInterval time.Duration,
	waitTimeout time.Duration,
) (string, UpgradeVersionList, error) {
	return waitForAvailableYStreamUpgrade(
		clusterID,
		preparation,
		waitInterval,
		waitTimeout,
		func() (bytes.Buffer, UpgradeVersionList, error) {
			output, err := u.ListUpgrades("-c", clusterID)
			if err != nil {
				return output, UpgradeVersionList{}, err
			}

			upgradeVersionList, err := u.ReflectUpgradeVersionList(output)
			if err != nil {
				return output, UpgradeVersionList{}, err
			}

			return output, upgradeVersionList, nil
		},
	)
}

func (u *upgradeService) CleanResources(clusterID string) (errors []error) {
	log.Logger.Debugf("Nothing to clean in Version Service")
	return
}

func (u *upgradeService) WaitForUpgradeToState(clusterID string, state string, timeout int) error {
	startTime := time.Now()
	for time.Now().Before(startTime.Add(time.Duration(timeout) * time.Minute)) {
		UD, err := u.DescribeUpgradeAndReflect(clusterID)
		if err != nil {
			return err
		} else {
			if UD.UpgradeState == state {
				return nil
			}
			time.Sleep(1 * time.Minute)
		}
	}
	return fmt.Errorf("ERROR!Timeout after %d minutes to wait for the upgrade into status %s of cluster %s",
		timeout, state, clusterID)
}
