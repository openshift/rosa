// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package rosacli

import (
	"bytes"
	"fmt"
	"sort"
	"strings"

	"github.com/Masterminds/semver"

	"github.com/openshift/rosa/tests/utils/helper"
	"github.com/openshift/rosa/tests/utils/log"
)

const VersionChannelGroupStable = "stable"
const VersionChannelGroupNightly = "nightly"
const VersionChannelGroupCandidate = "candidate"

type VersionService interface {
	ResourcesCleaner

	ReflectVersions(result bytes.Buffer) (*OpenShiftVersionTableList, error)
	ListVersions(channelGroup string, hostedCP bool, flags ...string) (bytes.Buffer, error)
	ListAndReflectVersions(
		channelGroup string,
		hostedCP bool,
		flags ...string,
	) (*OpenShiftVersionTableList, error)
	ListAndReflectJsonVersions(
		channelGroup string, hostedCP bool, flags ...string,
	) ([]*OpenShiftVersionJsonOutput, error)
}

type versionService struct {
	ResourcesService
}

func NewVersionService(client *Client) VersionService {
	return &versionService{
		ResourcesService: ResourcesService{
			client: client,
		},
	}
}

type OpenShiftVersionTableOutput struct {
	Version           string `json:"VERSION,omitempty"`
	Default           string `json:"DEFAULT,omitempty"`
	AvailableUpgrades string `json:"AVAILABLE UPGRADES,omitempty"`
}

type OpenShiftVersionJsonOutput struct {
	ID                string   `json:"id,omitempty"`
	RAWID             string   `json:"raw_id,omitempty"`
	ChannelGroup      string   `json:"channel_group,omitempty"`
	Enabled           bool     `json:"enabled,omitempty"`
	HCPDefault        bool     `json:"hosted_control_plane_default,omitempty"`
	HCPEnabled        bool     `json:"hosted_control_plane_enabled,omitempty"`
	Default           bool     `json:"default,omitempty"`
	AvailableUpgrades []string `json:"available_upgrades,omitempty"`
}

type OpenShiftVersionTableList struct {
	OpenShiftVersions []*OpenShiftVersionTableOutput `json:"OpenShiftVersions,omitempty"`
}

// Reflect versions
func (v *versionService) ReflectVersions(result bytes.Buffer) (versionList *OpenShiftVersionTableList, err error) {
	versionList = &OpenShiftVersionTableList{}
	theMap := v.client.Parser.TableData.Input(result).Parse().Output()
	for _, item := range theMap {
		version := &OpenShiftVersionTableOutput{}
		err = MapStructure(item, version)
		if err != nil {
			return versionList, err
		}
		versionList.OpenShiftVersions = append(versionList.OpenShiftVersions, version)
	}
	return versionList, err
}

// Reflect versions json
func (v *versionService) ReflectJsonVersions(
	result bytes.Buffer) (versionList []*OpenShiftVersionJsonOutput, err error) {
	versionList = []*OpenShiftVersionJsonOutput{}
	parser := v.client.Parser.JsonData.Input(result).Parse()
	theMap := parser.Output().([]interface{})
	for index := range theMap {
		version := &OpenShiftVersionJsonOutput{}
		vDetail := parser.DigObject(index).(map[string]interface{})
		err := MapStructure(vDetail, version)
		if err != nil {
			return versionList, err
		}
		versionList = append(versionList, version)
	}
	return versionList, err
}

// list version `rosa list version` or `rosa list version --hosted-cp`
func (v *versionService) ListVersions(channelGroup string, hostedCP bool, flags ...string) (bytes.Buffer, error) {
	listVersion := v.client.Runner.
		Cmd("list", "versions").
		CmdFlags(flags...)

	if hostedCP {
		listVersion.AddCmdFlags("--hosted-cp")
	}

	if channelGroup != "" {
		listVersion.AddCmdFlags("--channel-group", channelGroup)
	}

	return listVersion.Run()
}

func (v *versionService) ListAndReflectVersions(
	channelGroup string, hostedCP bool, flags ...string) (versionList *OpenShiftVersionTableList, err error) {
	var output bytes.Buffer
	output, err = v.ListVersions(channelGroup, hostedCP, flags...)
	if err != nil {
		return versionList, err
	}

	versionList, err = v.ReflectVersions(output)
	return versionList, err
}
func (v *versionService) ListAndReflectJsonVersions(
	channelGroup string, hostedCP bool, flags ...string) (versionList []*OpenShiftVersionJsonOutput, err error) {
	var output bytes.Buffer
	flags = append(flags, "-ojson")
	output, err = v.ListVersions(channelGroup, hostedCP, flags...)
	if err != nil {
		return versionList, err
	}

	versionList, err = v.ReflectJsonVersions(output)
	return versionList, err
}

func (v *versionService) CleanResources(clusterID string) (errors []error) {
	log.Logger.Debugf("Nothing to clean in Version Service")
	return
}

// This function will find the nearest lower OCP version which version is under `Major.{minor-sub}`.
// `strict` will find only the `Major.{minor-sub}` ones
func (vl *OpenShiftVersionTableList) FindNearestBackwardMinorVersion(
	version string, minorSub int64, strict bool, upgradable ...bool) (vs *OpenShiftVersionTableOutput, err error) {
	var baseVersionSemVer *semver.Version
	baseVersionSemVer, err = semver.NewVersion(version)
	if err != nil {
		return
	}
	nvl, err := vl.FilterVersionsSameMajorAndEqualOrLowerThanMinor(
		baseVersionSemVer.Major(),
		baseVersionSemVer.Minor()-minorSub,
		strict)
	if err != nil {
		return
	}
	if nvl, err = nvl.Sort(true); err == nil && nvl.Len() > 0 {
		if len(upgradable) == 1 && upgradable[0] {
			for _, nv := range nvl.OpenShiftVersions {
				if strings.Contains(nv.AvailableUpgrades, version) {
					vs = nv
				}
			}
		} else {
			vs = nvl.OpenShiftVersions[0]
		}

	}
	return

}

// This function will find the nearest lower OCP version which version is under `Major.minor.{optional-sub}`.
// `strict` will find only the `Major.monior,{optional-sub}` ones
func (vl *OpenShiftVersionTableList) FindNearestBackwardOptionalVersion(
	version string,
	optionalsub int,
	strict bool,
) (vs *OpenShiftVersionTableOutput, err error) {

	if optionalsub <= 0 {
		log.Logger.Errorf("optionsub must be equal or greater than 1")
		return
	}
	var baseVersionSemVer *semver.Version
	log.Logger.Debugf("Filter versions according to %s", version)
	baseVersionSemVer, err = semver.NewVersion(version)
	if err != nil {
		return
	}
	nvl, err := vl.FilterVersionsSameMajorAndEqualOrLowerThanMinor(
		baseVersionSemVer.Major(),
		baseVersionSemVer.Minor(),
		strict)
	if err != nil {
		return
	}
	results := []*OpenShiftVersionTableOutput{}
	optionalVersion, err := semver.NewVersion(version)
	if err != nil {
		return
	}
	if nvl, err = nvl.Sort(true); err == nil && nvl.Len() >= optionalsub {
		for _, nv := range nvl.OpenShiftVersions {
			currentVersion, _ := semver.NewVersion(nv.Version)
			if optionalVersion.GreaterThan(currentVersion) {
				results = append(results, nv)
			}
		}

	}
	if len(results) > optionalsub-1 {
		vs = results[optionalsub-1]
	}

	return

}

// HighestAvailableUpgradeInRange returns the highest version in a
// comma-separated available-upgrades list that is an upgrade over `floor` and
// not higher than `ceiling`, that is `floor` < entry <= `ceiling`.
//
// `floor` is exclusive so the result is always strictly newer than the version
// advertising it: scheduling a node pool "upgrade" to the same or an older
// version is not a valid upgrade. `ceiling` is inclusive so a target equal to
// the cluster version stays eligible.
//
// The input order is not trusted, so every entry is compared instead of
// assuming the advertised list is sorted. It returns an empty string when the
// list is empty or no entry falls in the range, and an error when an entry is
// not valid semver.
func HighestAvailableUpgradeInRange(availableUpgrades string, floor, ceiling *semver.Version) (string, error) {
	var highest string
	var highestSemVer *semver.Version
	for _, availableUpgrade := range helper.ParseCommaSeparatedStrings(availableUpgrades) {
		upgradeSemVer, err := semver.NewVersion(availableUpgrade)
		if err != nil {
			return "", err
		}
		if upgradeSemVer.GreaterThan(ceiling) || !upgradeSemVer.GreaterThan(floor) {
			continue
		}
		if highestSemVer == nil || upgradeSemVer.GreaterThan(highestSemVer) {
			highest = availableUpgrade
			highestSemVer = upgradeSemVer
		}
	}
	return highest, nil
}

// FindNearestBackwardUpgradePair finds a usable upgrade pair for a cluster
// running `ceilingVersion`: a `source` version from this list that is lower
// than `ceilingVersion`, together with the highest `target` that `source`
// advertises in AvailableUpgrades, that is newer than `source`, and that is
// not higher than `ceilingVersion`. A target equal to `ceilingVersion` is
// eligible; a target equal to or older than `source` is not, because that is
// not an upgrade.
//
// The search walks backward one optional (z-stream) version at a time from
// `ceilingVersion` using FindNearestBackwardOptionalVersion, which keeps the
// same major version but does cross minor boundaries downward, so the walk is
// only bounded by the entries present in the list. Sources that advertise no
// eligible target are skipped and the walk continues to the next lower version
// until the list is exhausted.
//
// Callers are therefore expected to pre-filter the list to the versions their
// cluster accepts, both by product (for example `rosa list versions
// --hosted-cp` for node pools) and by the lowest version the cluster tolerates
// (see FilterVersionsEqualOrHigherThan). Without that floor the walk can reach
// a source the cluster rejects even though the pair itself looks valid.
//
// It returns (nil, "", nil) when the list offers no such pair, so callers can
// skip rather than fail. Lookup and semver parse errors are returned instead.
func (vl *OpenShiftVersionTableList) FindNearestBackwardUpgradePair(ceilingVersion string) (
	source *OpenShiftVersionTableOutput, target string, err error) {
	ceilingSemVer, err := semver.NewVersion(ceilingVersion)
	if err != nil {
		return nil, "", err
	}

	currentVersion := ceilingVersion
	for {
		lowerVersion, findErr := vl.FindNearestBackwardOptionalVersion(currentVersion, 1, false)
		if findErr != nil {
			return nil, "", findErr
		}
		if lowerVersion == nil {
			log.Logger.Debugf("No version lower than %s is available in the list", currentVersion)
			return nil, "", nil
		}
		currentVersion = lowerVersion.Version

		sourceSemVer, parseErr := semver.NewVersion(lowerVersion.Version)
		if parseErr != nil {
			return nil, "", parseErr
		}
		target, err = HighestAvailableUpgradeInRange(lowerVersion.AvailableUpgrades, sourceSemVer, ceilingSemVer)
		if err != nil {
			return nil, "", err
		}
		if target != "" {
			log.Logger.Debugf("Got the upgrade pair %s -> %s, not higher than %s",
				lowerVersion.Version, target, ceilingVersion)
			return lowerVersion, target, nil
		}
		log.Logger.Debugf(
			"The lower version %s has no available upgrade at or below %s, continue to find next one",
			lowerVersion.Version, ceilingVersion)
	}
}

// Sort sort the version list from lower to higher (or reverse)
func (vl *OpenShiftVersionTableList) Sort(reverse bool) (nvl *OpenShiftVersionTableList, err error) {
	versionListIndexMap := make(map[string]*OpenShiftVersionTableOutput)
	var semVerList []*semver.Version
	var vSemVer *semver.Version
	for _, version := range vl.OpenShiftVersions {
		versionListIndexMap[version.Version] = version
		if vSemVer, err = semver.NewVersion(version.Version); err != nil {
			return
		} else {
			semVerList = append(semVerList, vSemVer)
		}
	}

	if reverse {
		sort.Sort(sort.Reverse(semver.Collection(semVerList)))
	} else {
		sort.Sort(semver.Collection(semVerList))
	}

	var sortedImageVersionList []*OpenShiftVersionTableOutput
	for _, semverVersion := range semVerList {
		sortedImageVersionList = append(sortedImageVersionList, versionListIndexMap[semverVersion.Original()])
	}

	nvl = &OpenShiftVersionTableList{
		OpenShiftVersions: sortedImageVersionList,
	}

	return
}

// FilterVersionsByMajorMinor filter the version list for all major/minor corresponding
// and returns a new `OpenShiftVersionList` struct
// `strict` will find only the `Major.minor` ones
func (vl *OpenShiftVersionTableList) FilterVersionsSameMajorAndEqualOrLowerThanMinor(
	major int64, minor int64, strict bool) (nvl *OpenShiftVersionTableList, err error) {
	var filteredVersions []*OpenShiftVersionTableOutput
	var semverVersion *semver.Version
	for _, version := range vl.OpenShiftVersions {
		if semverVersion, err = semver.NewVersion(version.Version); err != nil {
			return
		} else if semverVersion.Major() == major &&
			((strict && semverVersion.Minor() == minor) || (!strict && semverVersion.Minor() <= minor)) {
			filteredVersions = append(filteredVersions, version)
		}
	}

	nvl = &OpenShiftVersionTableList{
		OpenShiftVersions: filteredVersions,
	}

	return
}

// FilterVersionsByMajorMinor filter the version list for all lower versions than the given one
func (vl *OpenShiftVersionTableList) FilterVersionsLowerThan(
	version string) (nvl *OpenShiftVersionTableList, err error) {
	var givenSemVer *semver.Version
	givenSemVer, err = semver.NewVersion(version)

	var filteredVersions []*OpenShiftVersionTableOutput
	var semverVersion *semver.Version
	for _, version := range vl.OpenShiftVersions {
		if semverVersion, err = semver.NewVersion(version.Version); err != nil {
			return
		} else if semverVersion.LessThan(givenSemVer) {
			filteredVersions = append(filteredVersions, version)
		}
	}

	nvl = &OpenShiftVersionTableList{
		OpenShiftVersions: filteredVersions,
	}

	return
}

// FilterVersionsEqualOrHigherThan is the counterpart of FilterVersionsLowerThan:
// it keeps the entries that are at or above `version` and returns them as a new
// `OpenShiftVersionTableList`.
//
// It is meant for applying a cluster's lowest acceptable version as a floor
// before searching the list, for example the minimum node pool version a hosted
// control plane accepts, so a search cannot settle on a version the cluster
// would reject. It returns an error when `version` or any listed version is not
// valid semver.
func (vl *OpenShiftVersionTableList) FilterVersionsEqualOrHigherThan(
	version string) (*OpenShiftVersionTableList, error) {
	givenSemVer, err := semver.NewVersion(version)
	if err != nil {
		return nil, err
	}

	var filteredVersions []*OpenShiftVersionTableOutput
	for _, listedVersion := range vl.OpenShiftVersions {
		listedSemVer, parseErr := semver.NewVersion(listedVersion.Version)
		if parseErr != nil {
			return nil, parseErr
		}
		if !listedSemVer.LessThan(givenSemVer) {
			filteredVersions = append(filteredVersions, listedVersion)
		}
	}

	return &OpenShiftVersionTableList{
		OpenShiftVersions: filteredVersions,
	}, nil
}

// FilterVersionsSameMajor keeps the entries of the given major version and
// returns them as a new `OpenShiftVersionTableList`, in the order of the list it
// was called on.
//
// It is meant for bounding a search to one major version while leaving every
// minor of it selectable, which is what a stream-relative version requirement
// needs: pinning a minor would stop the list from following the catalog. It
// returns an error when a listed version is not valid semver, like its sibling
// filters, so an entry is never dropped without being reported.
func (vl *OpenShiftVersionTableList) FilterVersionsSameMajor(
	major int64) (*OpenShiftVersionTableList, error) {
	var filteredVersions []*OpenShiftVersionTableOutput
	for _, listedVersion := range vl.OpenShiftVersions {
		listedSemVer, err := semver.NewVersion(listedVersion.Version)
		if err != nil {
			return nil, err
		}
		if listedSemVer.Major() == major {
			filteredVersions = append(filteredVersions, listedVersion)
		}
	}

	return &OpenShiftVersionTableList{
		OpenShiftVersions: filteredVersions,
	}, nil
}

func (vl *OpenShiftVersionTableList) DefaultVersion() (defaultVersion *OpenShiftVersionTableOutput) {
	for _, version := range vl.OpenShiftVersions {
		if version.Default == "yes" {
			return version
		}
	}
	return vl.OpenShiftVersions[0]
}

// FindBaseAndNearestBackwardMinorVersion picks a base version that has a same-list
// nearest backward minor (e.g. y-1 when minorSub is 1). Prefer DEFAULT=yes when
// that version has a pair; otherwise use the newest version that does.
// minorSub selects Major.(minor-minorSub); strict limits matches to that exact minor
// when true, or Minor() <= (minor-minorSub) when false.
// When upgradable is true, the backward version must list the base in AvailableUpgrades.
// Returns (nil, nil, nil) when no pair exists in the list.
func (vl *OpenShiftVersionTableList) FindBaseAndNearestBackwardMinorVersion(
	minorSub int64, strict bool, upgradable ...bool) (
	base *OpenShiftVersionTableOutput, backward *OpenShiftVersionTableOutput, err error) {
	if vl == nil || vl.Len() == 0 {
		return nil, nil, nil
	}

	tryVersion := func(candidate *OpenShiftVersionTableOutput) (
		*OpenShiftVersionTableOutput, *OpenShiftVersionTableOutput, error) {
		found, findErr := vl.FindNearestBackwardMinorVersion(candidate.Version, minorSub, strict, upgradable...)
		if findErr != nil {
			return nil, nil, findErr
		}
		if found != nil {
			return candidate, found, nil
		}
		return nil, nil, nil
	}

	for _, version := range vl.OpenShiftVersions {
		if version.Default != "yes" {
			continue
		}
		base, backward, err = tryVersion(version)
		if err != nil || base != nil {
			return base, backward, err
		}
		break
	}

	sorted, err := vl.Sort(true)
	if err != nil {
		return nil, nil, err
	}
	for _, version := range sorted.OpenShiftVersions {
		base, backward, err = tryVersion(version)
		if err != nil || base != nil {
			return base, backward, err
		}
	}
	return nil, nil, nil
}

func (vl *OpenShiftVersionTableOutput) MajorMinor() (major int64, minor int64, majorMinorVersion string, err error) {
	var semverVersion *semver.Version
	if semverVersion, err = semver.NewVersion(vl.Version); err != nil {
		return
	}
	major = semverVersion.Major()
	minor = semverVersion.Minor()
	majorMinorVersion = fmt.Sprintf("%d.%d", major, minor)
	return
}

func (vl *OpenShiftVersionTableList) Len() int {
	return len(vl.OpenShiftVersions)
}

func (vl *OpenShiftVersionTableList) Latest() (*OpenShiftVersionTableOutput, error) {
	vl, err := vl.Sort(true)
	if err != nil {
		return nil, err
	}
	return vl.OpenShiftVersions[0], err

}

// Find version which can be used for Y stream upgrade
func (vl *OpenShiftVersionTableList) FindYStreamUpgradeVersions(
	clusterVerion string,
) (foundVersions []string, err error) {
	clusterBaseVersionSemVer, err := semver.NewVersion(clusterVerion)
	if err != nil {
		return foundVersions, err
	}
	for _, version := range vl.OpenShiftVersions {
		if version.Version != clusterVerion {
			continue
		}
		availableUpgradeVersions := strings.Split(version.AvailableUpgrades, ", ")
		for _, availableUpgradeVersion := range availableUpgradeVersions {
			baseVersionSemVer, err := semver.NewVersion(availableUpgradeVersion)
			if err != nil {
				return foundVersions, err
			}
			if baseVersionSemVer.Minor() > clusterBaseVersionSemVer.Minor() {
				foundVersions = append(foundVersions, availableUpgradeVersion)
			}
		}
		break
	}
	return foundVersions, err
}

// FindZStreamUpgradableVersion will find a z-stream upgradable version for the upgrade testing
// throttleVersion can be set to empty, it will use the lastest one who has availabel versions
// when throttleVersion set will find the versions who can be upgraded to a version and not higher than it
// For example, there is a cluster with version 4.15.19, but there is lower version can be upgraded to 4.15.19.
// A case need to test nodepool upgrade, a lower and upgradable version is needed which is no higher than 4.15.19
func (vl *OpenShiftVersionTableList) FindZStreamUpgradableVersion(throttleVersion string, step int) (
	vs *OpenShiftVersionTableOutput, err error) {
	log.Logger.Debugf("FindZStreamUpgradableVersion with throttle = %v and step %v", throttleVersion, step)

	if step <= 0 {
		log.Logger.Errorf("step must be equal or greater than 1")
		err = fmt.Errorf("step must be equal or greater than 1")
		return
	}

	if throttleVersion != "" {
		log.Logger.Debugf("Got throttle version %s for version scan", throttleVersion)
		vl, err = vl.FilterVersionsLowerThan(throttleVersion)
		if err != nil {
			return nil, err
		}
		// Constrain to the same major.minor stream so we never cross stream
		// boundaries (e.g. picking 4.22.x when the throttle is 5.0.0).
		throttleSemVer, parseErr := semver.NewVersion(throttleVersion)
		if parseErr != nil {
			return nil, parseErr
		}
		vl, err = vl.FilterVersionsSameMajorAndEqualOrLowerThanMinor(
			throttleSemVer.Major(), throttleSemVer.Minor(), true)
		if err != nil {
			return nil, err
		}
	}
	log.Logger.Debugf("Got %d versions for version scan", vl.Len())
	for _, version := range vl.OpenShiftVersions {
		log.Logger.Debugf("Analyze version = %v", version.Version)
		semVersion, err := semver.NewVersion(version.Version)
		if err != nil {
			return nil, err
		}
		log.Logger.Debugf("Available upgrades are: %v", version.AvailableUpgrades)
		availableUpgrades := helper.ParseCommaSeparatedStrings(version.AvailableUpgrades)
		for _, availabelUpgrade := range availableUpgrades {
			auVersion, err := semver.NewVersion(availabelUpgrade)
			if err != nil {
				return nil, err
			}
			if semVersion.Minor() == auVersion.Minor() &&
				semVersion.Patch()+int64(step) == auVersion.Patch() {
				log.Logger.Debugf(
					"Got the version %s match condition of lower than %s, and z stream with steps %d upgrade",
					version.Version, throttleVersion, step)
				return version, nil
			}
		}

		log.Logger.Debugf("Skip version %s which is not match", version.Version)
	}
	return
}

// FindYStreamUpgradableVersion will find a y-stream upgradable version  testing
// throttleVersion can be empty, will use the lastest one who has availabel versions
// when throttleVersion not empty will find the versions who can be upgraded to a version which
// is not higher than throttleVersion
// For example, there is a cluster with version 4.15.19,
// but there is lower version can be upgraded to 4.15.19.
// There is a case need to test nodepool upgrade,
// a lower and upgradable version is needed which is no higher than 4.15.19
func (vl *OpenShiftVersionTableList) FindYStreamUpgradableVersion(throttleVersion string) (
	vs *OpenShiftVersionTableOutput, err error) {
	log.Logger.Debugf("FindYStreamUpgradableVersion with throttle = %v", throttleVersion)
	if throttleVersion != "" {
		vl, err = vl.FilterVersionsLowerThan(throttleVersion)
		if err != nil {
			return nil, err
		}
	}

	vl, _ = vl.Sort(true)

	for _, version := range vl.OpenShiftVersions {
		log.Logger.Debugf("Analyze version = %v", version.Version)
		semVersion, _ := semver.NewVersion(version.Version)
		if err != nil {
			return nil, err
		}
		availableUpgrades := helper.ParseCommaSeparatedStrings(version.AvailableUpgrades)
		for _, av := range availableUpgrades {
			parsedAV, _ := semver.NewVersion(av)
			if parsedAV.Minor() == semVersion.Minor()+1 {
				vs = version
				return
			}
		}
		log.Logger.Debugf("Version %v is ignored", version.Version)
		log.Logger.Debugf("Available upgrades are: %v", version.AvailableUpgrades)
	}
	return
}

func (vl *OpenShiftVersionTableList) FindUpperYStreamVersion(channelGroup string, clusterVersion string) (
	string, string, error) {
	// Sorted version from high to low
	sortedVersionList, err := vl.Sort(true)
	if err != nil {
		return "", "", err
	}
	versions, err := sortedVersionList.FindYStreamUpgradeVersions(clusterVersion)
	if err != nil {
		return "", "", err
	}
	if len(versions) == 0 {
		return "", "", nil
	} else {
		upgradingVersion := versions[len(versions)-1]
		upgradingMajorVersion := helper.SplitMajorVersion(upgradingVersion)
		return upgradingVersion, upgradingMajorVersion, nil
	}
}

// This function will find the expected version of IAM roles after manual upgrade
// The version actually is the mayjor version of the latest cluster version
func (vl *OpenShiftVersionTableList) FindDefaultUpdatedPolicyVersion() (string, error) {
	sortedVersionList, err := vl.Sort(true)
	if err != nil {
		return "", err
	}
	latestVersionFromOutput := sortedVersionList.OpenShiftVersions[0].Version
	latestMajorVersion := helper.SplitMajorVersion(latestVersionFromOutput)
	return latestMajorVersion, nil
}
