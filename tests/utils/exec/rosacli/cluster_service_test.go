// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package rosacli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/openshift/rosa/tests/utils/constants"
)

const testClusterID = "1234abcd"

var _ = Describe("Y-stream channel helpers", func() {
	It("computes the next-minor channel from the profile channel group", func() {
		channel, err := computeNextMinorChannel("stable", "4.19.12")

		Expect(err).ToNot(HaveOccurred())
		Expect(channel).To(Equal("stable-4.20"))
	})

	It("fails when the cluster version cannot be parsed", func() {
		_, err := computeNextMinorChannel("stable", "y-1")

		Expect(err).To(MatchError(ContainSubstring("failed to parse cluster version")))
	})

	It("fails when the channel group is empty", func() {
		_, err := computeNextMinorChannel("", "4.19.12")

		Expect(err).To(MatchError(ContainSubstring("channel group is required")))
	})

	It("updates the channel when the current channel is empty", func() {
		var capturedClusterID string
		var capturedFlags []string

		preparation, err := prepareYStreamUpgradeChannel(
			testClusterID,
			"",
			"4.19.12",
			"stable",
			func(clusterID string, flags ...string) (bytes.Buffer, error) {
				capturedClusterID = clusterID
				capturedFlags = append([]string{}, flags...)
				return bytes.Buffer{}, nil
			},
		)

		Expect(err).ToNot(HaveOccurred())
		Expect(preparation.ClusterVersion).To(Equal("4.19.12"))
		Expect(preparation.CurrentChannel).To(Equal("stable-4.20"))
		Expect(preparation.DesiredChannel).To(Equal("stable-4.20"))
		Expect(capturedClusterID).To(Equal(testClusterID))
		Expect(capturedFlags).To(Equal([]string{"--channel", "stable-4.20", "-y"}))
	})

	It("does not update the channel when the desired channel is already set", func() {
		edited := false

		preparation, err := prepareYStreamUpgradeChannel(
			testClusterID,
			"stable-4.20",
			"4.19.12",
			"stable",
			func(clusterID string, flags ...string) (bytes.Buffer, error) {
				edited = true
				return bytes.Buffer{}, nil
			},
		)

		Expect(err).ToNot(HaveOccurred())
		Expect(preparation.DesiredChannel).To(Equal("stable-4.20"))
		Expect(edited).To(BeFalse())
	})

	It("fails when it needs to edit but no edit function is provided", func() {
		_, err := prepareYStreamUpgradeChannel(
			testClusterID,
			"",
			"4.19.12",
			"stable",
			nil,
		)

		Expect(err).To(MatchError(ContainSubstring("edit cluster function is required")))
	})

	It("wraps the editCluster error when channel update fails", func() {
		_, err := prepareYStreamUpgradeChannel(
			testClusterID,
			"stable-4.19",
			"4.19.12",
			"stable",
			func(clusterID string, flags ...string) (bytes.Buffer, error) {
				return bytes.Buffer{}, fmt.Errorf("boom")
			},
		)

		Expect(err).To(MatchError(ContainSubstring("failed to update cluster 1234abcd channel")))
		Expect(err).To(MatchError(ContainSubstring("boom")))
	})
})

var _ = Describe("Cluster wait helpers", func() {
	const clusterID = testClusterID

	It("fails fast when waiting without a cluster ID", func() {
		service := &clusterService{}

		err := service.WaitClusterStatus("", constants.Ready, 1, 1)

		Expect(err).To(MatchError(ContainSubstring("cluster ID is required")))
	})

	It("waits for ready status using describe output", func() {
		tempDir, err := os.MkdirTemp("", "fake-rosa-*")
		Expect(err).ToNot(HaveOccurred())
		defer os.RemoveAll(tempDir)

		textCountFile := filepath.Join(tempDir, "describe-count")
		jsonCountFile := filepath.Join(tempDir, "json-describe-count")
		scriptPath := filepath.Join(tempDir, "rosa")
		script := fmt.Sprintf(`#!/usr/bin/env bash
set -euo pipefail
text_count_file=%q
json_count_file=%q

if [[ "$1" == "describe" && "$2" == "cluster" ]]; then
  if [[ "$*" == *"--output json"* ]]; then
    count=0
    if [[ -f "$json_count_file" ]]; then
      count=$(<"$json_count_file")
    fi
    count=$((count + 1))
    printf '%%s' "$count" > "$json_count_file"
    printf '{"state":"waiting"}\n'
    exit 0
  fi

  count=0
  if [[ -f "$text_count_file" ]]; then
    count=$(<"$text_count_file")
  fi
  count=$((count + 1))
  printf '%%s' "$count" > "$text_count_file"

  if [[ "$count" -eq 1 ]]; then
    cat <<'EOF'
Name: fake
ID: 1234abcd
State: resuming
EOF
    else
    cat <<'EOF'
Name: fake
ID: 1234abcd
State: ready
EOF
    fi
    exit 0
fi

echo "unexpected args: $*" >&2
exit 1
`, textCountFile, jsonCountFile)
		err = os.WriteFile(scriptPath, []byte(script), 0755)
		Expect(err).ToNot(HaveOccurred())

		originalPath := os.Getenv("PATH")
		Expect(os.Setenv("PATH", tempDir+":"+originalPath)).To(Succeed())
		DeferCleanup(os.Setenv, "PATH", originalPath)

		client := NewClient()
		client.Runner.envs = prependPathEnv(tempDir)
		service := NewClusterService(client)

		err = service.WaitClusterStatus(clusterID, constants.Ready, 0, 0)

		Expect(err).ToNot(HaveOccurred())

		jsonCalls := "0"
		if content, readErr := os.ReadFile(jsonCountFile); readErr == nil {
			jsonCalls = string(content)
		}
		Expect(jsonCalls).To(Equal("0"))
	})

	It("keeps waiting while the cluster is still in waiting state", func() {
		ready, err := evaluateReadyClusterState(clusterID, &ClusterDescription{
			State: constants.Waiting,
		})

		Expect(err).ToNot(HaveOccurred())
		Expect(ready).To(BeFalse())
	})

	It("returns an error when the cluster description is missing", func() {
		ready, err := evaluateReadyClusterState(clusterID, nil)

		Expect(err).To(MatchError(ContainSubstring("no cluster description found")))
		Expect(ready).To(BeFalse())
	})

	It("returns an error when the cluster state is empty", func() {
		ready, err := evaluateReadyClusterState(clusterID, &ClusterDescription{
			State: "   ",
		})

		Expect(err).To(MatchError(ContainSubstring("returned an empty state")))
		Expect(ready).To(BeFalse())
	})

	It("returns a detailed error when the cluster enters an error state", func() {
		ready, err := evaluateReadyClusterState(clusterID, &ClusterDescription{
			State:                    constants.Error,
			ProvisioningErrorCode:    "AccessDenied",
			ProvisioningErrorMessage: "Missing operator role permissions",
			FailedInflightChecks:     "operator role validation failed",
		})

		Expect(err).To(MatchError(ContainSubstring("cluster 1234abcd is in error state")))
		Expect(err).To(MatchError(ContainSubstring("AccessDenied")))
		Expect(err).To(MatchError(ContainSubstring("Missing operator role permissions")))
		Expect(err).To(MatchError(ContainSubstring("operator role validation failed")))
		Expect(ready).To(BeFalse())
	})

	It("returns a basic error when the cluster enters an error state without provisioning details", func() {
		ready, err := evaluateReadyClusterState(clusterID, &ClusterDescription{
			State: constants.Error,
		})

		Expect(err).To(MatchError(ContainSubstring("cluster 1234abcd is in error state")))
		Expect(ready).To(BeFalse())
	})

	It("returns an uninstalling error while waiting for ready", func() {
		ready, err := evaluateReadyClusterState(clusterID, &ClusterDescription{
			State: constants.Uninstalling,
		})

		Expect(err).To(MatchError(ContainSubstring("Cannot wait for it ready")))
		Expect(ready).To(BeFalse())
	})

	It("keeps waiting while the cluster is resuming", func() {
		ready, err := evaluateReadyClusterState(clusterID, &ClusterDescription{
			State: "resuming",
		})

		Expect(err).ToNot(HaveOccurred())
		Expect(ready).To(BeFalse())
	})

	It("waits through transient states until the cluster becomes ready", func() {
		states := []string{constants.Waiting, constants.Ready}
		stateIndex := 0

		err := waitForClusterReadyStatus(
			clusterID,
			time.Nanosecond,
			time.Millisecond,
			func() (*ClusterDescription, error) {
				current := states[stateIndex]
				if stateIndex < len(states)-1 {
					stateIndex++
				}
				return &ClusterDescription{State: current}, nil
			},
		)

		Expect(err).ToNot(HaveOccurred())
	})

	It("checks the first ready state immediately before waiting", func() {
		err := waitForClusterReadyStatus(
			clusterID,
			time.Hour,
			time.Millisecond,
			func() (*ClusterDescription, error) {
				return &ClusterDescription{State: constants.Ready}, nil
			},
		)

		Expect(err).ToNot(HaveOccurred())
	})

	It("returns an explicit not-found error while waiting for ready", func() {
		err := waitForClusterReadyStatus(
			clusterID,
			time.Nanosecond,
			time.Millisecond,
			func() (*ClusterDescription, error) {
				return nil, fmt.Errorf("Cluster '%s' not found", clusterID)
			},
		)

		Expect(err).To(MatchError(ContainSubstring("cluster 1234abcd not found while waiting for it to become ready")))
	})

	It("recognizes the alternate not-found error wording", func() {
		err := waitForClusterReadyStatus(
			clusterID,
			time.Nanosecond,
			time.Millisecond,
			func() (*ClusterDescription, error) {
				return nil, fmt.Errorf("There is no cluster with identifier or name '%s'", clusterID)
			},
		)

		Expect(err).To(MatchError(ContainSubstring("cluster 1234abcd not found while waiting for it to become ready")))
	})

	It("includes the last known state in timeout errors", func() {
		err := formatReadyClusterTimeout(clusterID, 60*time.Minute, &ClusterDescription{
			State: constants.Installing,
		})

		Expect(err).To(MatchError(ContainSubstring("timeout for cluster ready waiting after 60 mins")))
		Expect(err).To(MatchError(ContainSubstring("last state: installing")))
	})

	It("handles timeout errors without a last description", func() {
		err := formatReadyClusterTimeout(clusterID, time.Minute, nil)

		Expect(err).To(MatchError(ContainSubstring("timeout for cluster ready waiting after 1 mins")))
	})

	It("resets runner format after JSON describe errors", func() {
		tempDir, err := os.MkdirTemp("", "fake-rosa-error-*")
		Expect(err).ToNot(HaveOccurred())
		defer os.RemoveAll(tempDir)

		scriptPath := filepath.Join(tempDir, "rosa")
		script := `#!/usr/bin/env bash
echo "boom" >&2
exit 1
`
		err = os.WriteFile(scriptPath, []byte(script), 0755)
		Expect(err).ToNot(HaveOccurred())

		originalPath := os.Getenv("PATH")
		Expect(os.Setenv("PATH", tempDir+":"+originalPath)).To(Succeed())
		DeferCleanup(os.Setenv, "PATH", originalPath)

		client := NewClient()
		client.Runner.envs = prependPathEnv(tempDir)
		service := NewClusterService(client)

		_, err = service.GetJSONClusterDescription(clusterID)

		Expect(err).To(HaveOccurred())
		Expect(client.Runner.runnerCfg.format).To(Equal(defaultRunnerFormat))
	})
})

var _ = Describe("ReflectClusterDescription", func() {
	It("parses a description whose Failed Inflight Checks block scalar has indented, dash-less content", func() {
		output := `
Name:                       mycluster
ID:                         1234abcd
State:                      error
Failed Inflight Checks:
  ID:                 1a2b3c4d
  Last run:           Jan  2 2026 15:04:05 UTC
    - Details for 'subnet-abc':
        - Invalid configurations on subnet 'subnet-abc' have been identified:
            - no route to NAT gateway

  Please run ` + "`rosa verify network -c 1234abcd`" + ` after adjusting the configuration.
`
		c := &clusterService{ResourcesService: ResourcesService{client: &Client{Parser: NewParser()}}}
		var buf bytes.Buffer
		buf.WriteString(output)

		description, err := c.ReflectClusterDescription(buf)

		Expect(err).ToNot(HaveOccurred())
		Expect(description.Name).To(Equal("mycluster"))
		Expect(description.FailedInflightChecks).To(ContainSubstring("1a2b3c4d"))
		Expect(description.FailedInflightChecks).To(ContainSubstring("no route to NAT gateway"))
	})
})

func prependPathEnv(prefix string) []string {
	envs := os.Environ()
	for index, env := range envs {
		if strings.HasPrefix(env, "PATH=") {
			envs[index] = "PATH=" + prefix + ":" + strings.TrimPrefix(env, "PATH=")
			return envs
		}
	}

	return append(envs, "PATH="+prefix)
}

var _ = Describe("Advertised upgrade targets", func() {
	parseClusterDescription := func(description string) *jsonData {
		return NewParser().JsonData.Input(*bytes.NewBufferString(description)).Parse()
	}

	It("returns the cluster version and the advertised targets", func() {
		clusterVersion, targets, err := advertisedUpgradeTargets(
			parseClusterDescription(`{"version":{"raw_id":"5.0.3","available_upgrades":["5.0.4","5.1.0"]}}`),
			testClusterID,
		)

		Expect(err).ToNot(HaveOccurred())
		Expect(clusterVersion).To(Equal("5.0.3"))
		Expect(targets).To(Equal([]string{"5.0.4", "5.1.0"}))
	})

	It("returns an empty target list when the cluster is offered no upgrade", func() {
		clusterVersion, targets, err := advertisedUpgradeTargets(
			parseClusterDescription(`{"version":{"raw_id":"5.0.3"}}`),
			testClusterID,
		)

		Expect(err).ToNot(HaveOccurred())
		Expect(clusterVersion).To(Equal("5.0.3"))
		Expect(targets).To(Equal([]string{}))
	})

	It("returns an empty target list when the advertised list is empty", func() {
		_, targets, err := advertisedUpgradeTargets(
			parseClusterDescription(`{"version":{"raw_id":"5.0.3","available_upgrades":[]}}`),
			testClusterID,
		)

		Expect(err).ToNot(HaveOccurred())
		Expect(targets).To(Equal([]string{}))
	})

	It("fails when the cluster description carries no version", func() {
		_, _, err := advertisedUpgradeTargets(
			parseClusterDescription(`{"version":{"raw_id":"  "}}`),
			testClusterID,
		)

		Expect(err).To(MatchError(ContainSubstring("returned an empty raw version")))
	})

	It("fails when the advertised upgrades are not a list", func() {
		_, _, err := advertisedUpgradeTargets(
			parseClusterDescription(`{"version":{"raw_id":"5.0.3","available_upgrades":"5.0.4"}}`),
			testClusterID,
		)

		Expect(err).To(MatchError(ContainSubstring("available_upgrades of unexpected type string")))
	})

	It("fails when an advertised upgrade is not a version string", func() {
		_, _, err := advertisedUpgradeTargets(
			parseClusterDescription(`{"version":{"raw_id":"5.0.3","available_upgrades":[504]}}`),
			testClusterID,
		)

		Expect(err).To(MatchError(ContainSubstring("upgrade target 504 of unexpected type")))
	})
})

var _ = Describe("Cluster upgrade completion wait", func() {
	const clusterID = testClusterID

	descriptions := func(items ...*ClusterDescription) func() (*ClusterDescription, error) {
		index := 0
		return func() (*ClusterDescription, error) {
			description := items[min(index, len(items)-1)]
			index++
			return description, nil
		}
	}

	It("returns once the cluster runs the target version and is ready", func() {
		getDescription := descriptions(
			&ClusterDescription{OpenshiftVersion: "4.19.12", State: constants.Ready},
			&ClusterDescription{OpenshiftVersion: "4.19.14", State: "installing"},
			&ClusterDescription{OpenshiftVersion: " 4.19.14 ", State: " ready "},
		)

		err := waitForClusterUpgradeCompleted(clusterID, "4.19.14", time.Millisecond, time.Minute, getDescription)

		Expect(err).ToNot(HaveOccurred())
	})

	It("uses the default poll values when interval and timeout are non-positive", func() {
		getDescription := descriptions(
			&ClusterDescription{OpenshiftVersion: "4.19.12", State: constants.Ready},
		)

		err := waitForClusterUpgradeCompleted(clusterID, "4.19.14", 0, 0, getDescription)

		Expect(err).To(MatchError(ContainSubstring(
			fmt.Sprintf("timeout after %s", defaultUpgradeCompletionPollTimeout))))
	})

	It("keeps waiting while the cluster is ready on the version it started from", func() {
		getDescription := descriptions(
			&ClusterDescription{OpenshiftVersion: "4.19.12", State: constants.Ready},
		)

		err := waitForClusterUpgradeCompleted(clusterID, "4.19.14", time.Millisecond, 20*time.Millisecond, getDescription)

		Expect(err).To(MatchError(ContainSubstring("timeout")))
		Expect(err).To(MatchError(ContainSubstring(`last observed version "4.19.12" in state "ready"`)))
		Expect(err).To(MatchError(ContainSubstring("upgrade to 4.19.14")))
	})

	It("reports the last state when the cluster reaches the target but never returns to ready", func() {
		getDescription := descriptions(
			&ClusterDescription{OpenshiftVersion: "4.19.14", State: "installing"},
		)

		err := waitForClusterUpgradeCompleted(clusterID, "4.19.14", time.Millisecond, 20*time.Millisecond, getDescription)

		Expect(err).To(MatchError(ContainSubstring(`last observed version "4.19.14" in state "installing"`)))
	})

	It("keeps polling through a failed read and reports it on timeout", func() {
		getDescription := func() (*ClusterDescription, error) {
			return nil, fmt.Errorf("describe failed")
		}

		err := waitForClusterUpgradeCompleted(clusterID, "4.19.14", time.Millisecond, 20*time.Millisecond, getDescription)

		Expect(err).To(MatchError(ContainSubstring("last error: describe failed")))
		Expect(err).To(MatchError(ContainSubstring(`last observed version "unknown" in state "unknown"`)))
	})

	It("does not report a read failure it recovered from", func() {
		calls := 0
		getDescription := func() (*ClusterDescription, error) {
			calls++
			if calls == 1 {
				return nil, fmt.Errorf("describe failed")
			}
			return &ClusterDescription{OpenshiftVersion: "4.19.12", State: constants.Ready}, nil
		}

		err := waitForClusterUpgradeCompleted(clusterID, "4.19.14", time.Millisecond, 20*time.Millisecond, getDescription)

		Expect(err).To(MatchError(ContainSubstring(`last observed version "4.19.12" in state "ready"`)))
		Expect(err).ToNot(MatchError(ContainSubstring("last error")))
	})

	It("recovers after a failed read", func() {
		calls := 0
		getDescription := func() (*ClusterDescription, error) {
			calls++
			if calls == 1 {
				return nil, fmt.Errorf("describe failed")
			}
			return &ClusterDescription{OpenshiftVersion: "4.19.14", State: constants.Ready}, nil
		}

		err := waitForClusterUpgradeCompleted(clusterID, "4.19.14", time.Millisecond, time.Minute, getDescription)

		Expect(err).ToNot(HaveOccurred())
	})

	It("stops waiting when the cluster reaches a state it cannot recover from", func() {
		getDescription := descriptions(
			&ClusterDescription{
				OpenshiftVersion:      "4.19.12",
				State:                 constants.Error,
				ProvisioningErrorCode: "OCM3999",
			},
		)

		err := waitForClusterUpgradeCompleted(clusterID, "4.19.14", time.Minute, time.Hour, getDescription)

		Expect(err).To(MatchError(ContainSubstring("cannot complete its upgrade to 4.19.14")))
		Expect(err).To(MatchError(ContainSubstring("OCM3999")))
	})

	It("stops waiting when the cluster is gone", func() {
		getDescription := func() (*ClusterDescription, error) {
			return nil, fmt.Errorf("There is no cluster with identifier or name '%s'", clusterID)
		}

		err := waitForClusterUpgradeCompleted(clusterID, "4.19.14", time.Minute, time.Hour, getDescription)

		Expect(err).To(MatchError(ContainSubstring("not found while waiting for its upgrade to complete")))
	})

	It("stops waiting when no cluster description is returned", func() {
		getDescription := func() (*ClusterDescription, error) {
			return nil, nil
		}

		err := waitForClusterUpgradeCompleted(clusterID, "4.19.14", time.Minute, time.Hour, getDescription)

		Expect(err).To(MatchError(ContainSubstring("no cluster description found")))
	})

	It("fails fast without a cluster ID", func() {
		err := waitForClusterUpgradeCompleted("  ", "4.19.14", time.Millisecond, time.Minute, nil)

		Expect(err).To(MatchError(ContainSubstring("cluster ID is required")))
	})

	It("fails fast without a target version", func() {
		err := waitForClusterUpgradeCompleted(clusterID, "  ", time.Millisecond, time.Minute, nil)

		Expect(err).To(MatchError(ContainSubstring("target version is required")))
	})
})
