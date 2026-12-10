// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package e2e

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/openshift/rosa/pkg/aws"
	"github.com/openshift/rosa/pkg/rosa"
	"github.com/openshift/rosa/pkg/tagging"
	"github.com/openshift/rosa/tests/ci/labels"
	"github.com/openshift/rosa/tests/utils/config"
	"github.com/openshift/rosa/tests/utils/constants"
	"github.com/openshift/rosa/tests/utils/exec/rosacli"
	"github.com/openshift/rosa/tests/utils/helper"
)

// The specs in this file assert CLI exit status and OCM read-back only. They never wait
// for a worker to register and never poll EC2, so a worker that fails to register cannot
// hide whether the CLI and OCM handled a day-2 tag edit correctly.
//
// The two specs that edit node-pool tags each create and delete their own zero-replica
// pool, so no spec here mutates a pool it shares with another; see createDay2TagPool.
// The remaining specs only read an existing fixture pool, or name one in an edit the CLI
// rejects before it writes anything to OCM. Cluster tags are shared, so every spec that
// edits them registers its restore before its first edit and verifies the restore against
// OCM. The CI runner starts the suite serially (no --procs/-p), so those restores cannot
// race.
var _ = Describe("HCP day-2 AWS tags", labels.Runtime.Day2, func() {
	var cli *rosacli.Client
	var runtime *rosa.Runtime
	var clusterKey string
	var supported bool
	var hosted bool

	BeforeEach(func() {
		clusterKey = config.GetClusterID()
		Expect(clusterKey).NotTo(BeEmpty(), "CLUSTER_ID is required")
		cli = rosacli.NewClient()
		description, err := cli.Cluster.GetJSONClusterDescription(clusterKey)
		Expect(err).NotTo(HaveOccurred(), "describe cluster %s", clusterKey)
		hosted = description.DigBool("hypershift", "enabled")
		version := description.DigString("version", "raw_id")
		supported, err = tagging.SupportsControlPlaneVersion(version)
		Expect(err).NotTo(HaveOccurred(), "parse control-plane version %q", version)
		runtime = rosa.NewRuntime().WithOCM()
		DeferCleanup(runtime.Cleanup)
	})

	It("adds and updates cluster tags and propagates them to node pools in OCM",
		labels.Feature.Cluster, labels.High, func() {
			if !hosted || !supported {
				Skip("requires a ROSA HCP 4.20+ fixture")
			}
			poolID := existingFixtureNodePoolID(cli, clusterKey)
			original, err := runtime.OCMClient.GetClusterUserTags(clusterKey)
			Expect(err).NotTo(HaveOccurred(), "read original cluster customer tags")
			const key = "ROSA Day2 Cluster"
			Expect(original).NotTo(HaveKey(key), "cluster fixture must not already contain test tag %q", key)
			poolTags, err := runtime.OCMClient.GetNodePoolUserTags(clusterKey, poolID)
			Expect(err).NotTo(HaveOccurred(), "read original customer tags for pool %s", poolID)
			Expect(poolTags).NotTo(HaveKey(key),
				"pool %s must not override cluster propagation test tag %q", poolID, key)
			DeferCleanup(func() {
				out, restoreErr := cli.Cluster.EditCluster(clusterKey,
					"--tags", aws.FormatUserTagsList(original))
				Expect(restoreErr).NotTo(HaveOccurred(), "restore cluster tags: %s", out.String())
				eventuallyClusterTags(runtime, clusterKey).Should(Equal(original),
					"OCM cluster tags should match the original set after the restore")
			})

			for _, value := range []string{"Finance Team", "Platform Team"} {
				desired := copyTagSet(original)
				desired[key] = value
				out, editErr := cli.Cluster.EditCluster(clusterKey,
					"--tags", aws.FormatUserTagsList(desired))
				Expect(editErr).NotTo(HaveOccurred(), "set cluster tag %q=%q: %s", key, value, out.String())
				eventuallyClusterTags(runtime, clusterKey).Should(Equal(desired),
					"OCM cluster tags should contain %q=%q", key, value)
				eventuallyPoolTags(runtime, clusterKey, poolID).Should(HaveKeyWithValue(key, value),
					"OCM pool %s should inherit cluster tag %q=%q", poolID, key, value)
			}

			out, err := cli.Cluster.EditCluster(clusterKey,
				"--tags", aws.FormatUserTagsList(original))
			Expect(err).NotTo(HaveOccurred(), "remove temporary cluster tag %q: %s", key, out.String())
			eventuallyClusterTags(runtime, clusterKey).Should(Equal(original),
				"OCM cluster tags should match original set after omitting %q", key)
		})

	It("clears all customer cluster tags in OCM",
		labels.Feature.Cluster, labels.High, func() {
			if !hosted || !supported {
				Skip("requires a ROSA HCP 4.20+ fixture")
			}
			original, err := runtime.OCMClient.GetClusterUserTags(clusterKey)
			Expect(err).NotTo(HaveOccurred(), "read original cluster customer tags before clear")
			DeferCleanup(func() {
				out, restoreErr := cli.Cluster.EditCluster(clusterKey,
					"--tags", aws.FormatUserTagsList(original))
				Expect(restoreErr).NotTo(HaveOccurred(), "restore cleared cluster tags: %s", out.String())
				eventuallyClusterTags(runtime, clusterKey).Should(Equal(original),
					"OCM cluster tags should match the original set after the restore")
			})

			const key = "ROSA Day2 Cluster Clear"
			Expect(original).NotTo(HaveKey(key), "cluster fixture must not already contain test tag %q", key)
			desired := copyTagSet(original)
			desired[key] = "temporary"
			out, err := cli.Cluster.EditCluster(clusterKey, "--tags", aws.FormatUserTagsList(desired))
			Expect(err).NotTo(HaveOccurred(), "seed cluster tag before clearing: %s", out.String())
			eventuallyClusterTags(runtime, clusterKey).Should(Equal(desired),
				"seeded cluster tags should persist")

			out, err = cli.Cluster.EditCluster(clusterKey, "--tags", "")
			Expect(err).NotTo(HaveOccurred(), "clear all customer cluster tags: %s", out.String())
			eventuallyClusterTags(runtime, clusterKey).Should(BeEmpty(),
				"OCM cluster customer tags should be empty")
		})

	It("adds and updates pool tag overrides and removes them in OCM",
		labels.Feature.Machinepool, labels.High, func() {
			if !hosted || !supported {
				Skip("requires a ROSA HCP 4.20+ fixture")
			}
			poolID := createDay2TagPool(cli, clusterKey)
			clusterTags, err := runtime.OCMClient.GetClusterUserTags(clusterKey)
			Expect(err).NotTo(HaveOccurred(), "read inherited cluster customer tags")
			poolTags, err := runtime.OCMClient.GetNodePoolUserTags(clusterKey, poolID)
			Expect(err).NotTo(HaveOccurred(), "read original pool customer tags for %s", poolID)
			original := tagging.PoolOverrides(clusterTags, poolTags)
			const key = "ROSA Day2 Pool"
			// A second override that every edit keeps, so removing `key` stays a partial
			// removal. Without it the final edit would send an empty set, which the CLI
			// treats as clear-all, and this spec would stop covering anything the
			// clear-overrides spec below does not already cover.
			const keeper = "ROSA Day2 Pool Keep"
			Expect(original).To(BeEmpty(),
				"a freshly created pool %s should expose no overrides of its own", poolID)
			// No tag restore is registered: the pool belongs to this spec and
			// createDay2TagPool's cleanup deletes it, so a restore would only add a
			// no-op edit that could fail after the real assertions have passed.

			for _, value := range []string{"Finance Team", "Platform Team"} {
				desired := copyTagSet(original)
				desired[keeper] = "keep"
				desired[key] = value
				out, editErr := cli.MachinePool.EditMachinePool(clusterKey, poolID,
					"--tags", aws.FormatUserTagsList(desired))
				Expect(editErr).NotTo(HaveOccurred(), "set pool tag %q=%q: %s", key, value, out.String())
				eventuallyPoolOverrides(runtime, clusterKey, poolID, clusterTags).Should(Equal(desired),
					"OCM pool overrides should contain %q=%q", key, value)
			}

			retained := copyTagSet(original)
			retained[keeper] = "keep"
			out, err := cli.MachinePool.EditMachinePool(clusterKey, poolID,
				"--tags", aws.FormatUserTagsList(retained))
			Expect(err).NotTo(HaveOccurred(), "remove temporary pool tag %q: %s", key, out.String())
			eventuallyPoolOverrides(runtime, clusterKey, poolID, clusterTags).Should(Equal(retained),
				"OCM pool overrides should drop %q and keep %q", key, keeper)
		})

	It("clears pool overrides in OCM while retaining inherited cluster tags",
		labels.Feature.Machinepool, labels.High, func() {
			if !hosted || !supported {
				Skip("requires a ROSA HCP 4.20+ fixture")
			}
			// The spec seeds its own cluster tag so that "inherited" has a value it knows.
			// Against the fixture's tags alone a cleared pool could equal the cluster by
			// both being empty, which would prove nothing. The pool then overrides that
			// same key with a different value, so the override is visible through
			// tagging.PoolOverrides, and clearing has a specific value to fall back to.
			poolID := createDay2TagPool(cli, clusterKey)
			originalClusterTags, err := runtime.OCMClient.GetClusterUserTags(clusterKey)
			Expect(err).NotTo(HaveOccurred(), "read original cluster customer tags before pool clear")
			poolTags, err := runtime.OCMClient.GetNodePoolUserTags(clusterKey, poolID)
			Expect(err).NotTo(HaveOccurred(), "read original pool customer tags before clear")
			Expect(tagging.PoolOverrides(originalClusterTags, poolTags)).To(BeEmpty(),
				"a freshly created pool %s should expose no overrides of its own", poolID)

			const key = "ROSA Day2 Pool Clear"
			const inheritedValue = "from the cluster"
			const overrideValue = "from the pool"
			Expect(originalClusterTags).NotTo(HaveKey(key),
				"cluster fixture must not already contain test tag %q", key)

			// Registered before the cluster edit below, so the shared cluster tags go back
			// even if a later assertion fails. Ginkgo runs cleanups last-registered first,
			// so this one runs while the pool still exists and can confirm the pool stops
			// inheriting the tag once the cluster no longer carries it.
			DeferCleanup(func() {
				out, restoreErr := cli.Cluster.EditCluster(clusterKey,
					"--tags", aws.FormatUserTagsList(originalClusterTags))
				Expect(restoreErr).NotTo(HaveOccurred(), "restore cluster tags: %s", out.String())
				eventuallyClusterTags(runtime, clusterKey).Should(Equal(originalClusterTags),
					"OCM cluster tags should match the original set after the restore")
				if CurrentSpecReport().Failed() {
					// The body may have stopped with the override still stored, in which
					// case the pool keeps its own value for the key and this check could
					// only time out and bury the real failure.
					return
				}
				eventuallyPoolTags(runtime, clusterKey, poolID).ShouldNot(HaveKey(key),
					"pool %s should stop inheriting %q once the cluster no longer carries it",
					poolID, key)
			})

			seededClusterTags := copyTagSet(originalClusterTags)
			seededClusterTags[key] = inheritedValue
			out, err := cli.Cluster.EditCluster(clusterKey,
				"--tags", aws.FormatUserTagsList(seededClusterTags))
			Expect(err).NotTo(HaveOccurred(),
				"seed cluster tag %q=%q: %s", key, inheritedValue, out.String())
			eventuallyClusterTags(runtime, clusterKey).Should(Equal(seededClusterTags),
				"OCM cluster tags should contain %q=%q", key, inheritedValue)
			eventuallyPoolTags(runtime, clusterKey, poolID).
				Should(HaveKeyWithValue(key, inheritedValue),
					"pool %s should inherit cluster tag %q=%q", poolID, key, inheritedValue)

			override := map[string]string{key: overrideValue}
			out, err = cli.MachinePool.EditMachinePool(clusterKey, poolID,
				"--tags", aws.FormatUserTagsList(override))
			Expect(err).NotTo(HaveOccurred(),
				"override inherited tag %q with %q: %s", key, overrideValue, out.String())
			eventuallyPoolOverrides(runtime, clusterKey, poolID, seededClusterTags).
				Should(Equal(override),
					"OCM should record %q=%q as an override on pool %s", key, overrideValue, poolID)
			eventuallyPoolTags(runtime, clusterKey, poolID).
				Should(HaveKeyWithValue(key, overrideValue),
					"the pool value should win over the inherited one while the override exists")

			out, err = cli.MachinePool.EditMachinePool(clusterKey, poolID, "--tags", "")
			Expect(err).NotTo(HaveOccurred(), "clear all pool overrides: %s", out.String())
			eventuallyPoolTags(runtime, clusterKey, poolID).Should(Equal(seededClusterTags),
				"pool %s should show exactly the cluster tags once its overrides are cleared", poolID)
			eventuallyPoolOverrides(runtime, clusterKey, poolID, seededClusterTags).Should(BeEmpty(),
				"pool %s should store no overrides after clearing", poolID)
		})

	It("rejects cluster and machine-pool tags on classic clusters", labels.Feature.Cluster,
		labels.Feature.Machinepool, labels.Medium, func() {
			if hosted {
				Skip("requires a classic ROSA fixture")
			}
			out, editErr := cli.Cluster.EditCluster(clusterKey, "--tags", "day2:test")
			Expect(editErr).To(HaveOccurred(), "reject classic cluster tag edit: %s", out.String())
			Expect(out.String()).To(ContainSubstring("Hosted Control Plane"),
				"classic cluster error should explain HCP requirement")
			pools, listErr := cli.MachinePool.ListAndReflectMachinePools(clusterKey)
			Expect(listErr).NotTo(HaveOccurred(), "list classic machine pools")
			Expect(pools.MachinePools).NotTo(BeEmpty(), "classic fixture needs a machine pool")
			out, editErr = cli.MachinePool.EditMachinePool(clusterKey, pools.MachinePools[0].ID,
				"--tags", "day2:test")
			Expect(editErr).To(HaveOccurred(), "reject classic machine-pool tag edit: %s", out.String())
			Expect(out.String()).To(ContainSubstring("Hosted Control Plane"),
				"classic pool error should explain HCP requirement")
		})

	It("rejects cluster and node-pool tags before HCP 4.20", labels.Feature.Cluster,
		labels.Feature.Machinepool, labels.Medium, func() {
			if !hosted || supported {
				Skip("requires a ROSA HCP pre-4.20 fixture")
			}
			poolID := existingFixtureNodePoolID(cli, clusterKey)
			out, editErr := cli.Cluster.EditCluster(clusterKey, "--tags", "day2:test")
			Expect(editErr).To(HaveOccurred(), "reject pre-4.20 cluster tag edit: %s", out.String())
			Expect(out.String()).To(ContainSubstring("4.20.0"),
				"cluster error should state minimum supported version")
			out, editErr = cli.MachinePool.EditMachinePool(clusterKey, poolID, "--tags", "day2:test")
			Expect(editErr).To(HaveOccurred(), "reject pre-4.20 node-pool tag edit: %s", out.String())
			Expect(out.String()).To(ContainSubstring("4.20.0"),
				"node-pool error should state minimum supported version")
		})

	It("rejects protected cluster and node-pool tag keys", labels.Feature.Cluster,
		labels.Feature.Machinepool, labels.Medium, func() {
			if !hosted || !supported {
				Skip("requires a ROSA HCP 4.20+ fixture")
			}
			poolID := existingFixtureNodePoolID(cli, clusterKey)
			out, editErr := cli.Cluster.EditCluster(clusterKey, "--tags", "red-hat-managed:bad")
			Expect(editErr).To(HaveOccurred(), "reject protected cluster tag: %s", out.String())
			out, editErr = cli.MachinePool.EditMachinePool(clusterKey, poolID,
				"--tags", `"kubernetes.io/cluster/test":bad`)
			Expect(editErr).To(HaveOccurred(), "reject protected node-pool tag: %s", out.String())
		})
})

// copyTagSet keeps the fixture's original customer tags separate from each desired edit.
func copyTagSet(tags map[string]string) map[string]string {
	copy := make(map[string]string, len(tags))
	for key, value := range tags {
		copy[key] = value
	}
	return copy
}

// createDay2TagPool creates a node pool the calling spec owns, and registers its deletion.
//
// The pool must be the spec's own. OCM's effective node-pool view cannot say whether a tag
// equal to an inherited cluster tag is also stored on the pool, so an edit built from that
// view drops such a key and OCM deletes the stored override, which no restore and no
// read-back could detect. On a pool created here there is nothing to lose.
//
// Zero replicas: these specs assert CLI and OCM state only, so no node has to register.
//
// Subnet and instance type are copied from a node pool of this same cluster, because both
// defaults are guesses about the fixture. Without --subnet the CLI picks from the cluster's
// first availability zone, which prompts when that zone holds several eligible private
// subnets and errors when it holds none. Without --instance-type it sends one hard-coded
// type, which the CLI then validates against the cluster's region and the account's quota,
// so it can be unavailable where the fixture's own type demonstrably is not. A value an
// existing pool already runs on needs no such guess.
func createDay2TagPool(cli *rosacli.Client, clusterKey string) string {
	GinkgoHelper()
	fixturePool := existingFixtureNodePool(cli, clusterKey)
	Expect(fixturePool.Subnet).NotTo(BeEmpty(),
		"cluster %s fixture pool %s must report a subnet to copy", clusterKey, fixturePool.ID)
	Expect(fixturePool.InstanceType).NotTo(BeEmpty(),
		"cluster %s fixture pool %s must report an instance type to copy", clusterKey, fixturePool.ID)
	// An HCP node pool name may be at most 15 characters, and GenerateRandomName joins
	// the prefix and the random suffix with a dash, so the prefix has to leave room for
	// both: 9 + 1 + 4 here.
	poolID := helper.GenerateRandomName("d2-ocmtag", 4)
	out, err := cli.MachinePool.CreateMachinePool(clusterKey, poolID,
		"--replicas", "0",
		"--subnet", fixturePool.Subnet,
		"--instance-type", fixturePool.InstanceType,
		"-y")
	Expect(err).NotTo(HaveOccurred(),
		"create zero-replica tag-test pool %s in subnet %s as %s: %s",
		poolID, fixturePool.Subnet, fixturePool.InstanceType, out.String())
	// Registered as soon as the pool exists, so every later failure still deletes it.
	DeferCleanup(func() {
		out, deleteErr := cli.MachinePool.DeleteMachinePool(clusterKey, poolID)
		Expect(deleteErr).NotTo(HaveOccurred(),
			"delete zero-replica tag-test pool %s: %s", poolID, out.String())
	})
	return poolID
}

// existingFixtureNodePool returns a node pool the fixture already has. Specs take its ID to
// read a pool or to name one in an edit they expect the CLI to reject; createDay2TagPool
// copies its subnet and instance type. The lowest ID is chosen rather than whichever entry
// the API happens to list first, so the choice is the same on every run.
func existingFixtureNodePool(cli *rosacli.Client, clusterKey string) *rosacli.NodePool {
	GinkgoHelper()
	pools, err := cli.MachinePool.ListAndReflectNodePools(clusterKey)
	Expect(err).NotTo(HaveOccurred(), "list node pools for cluster %s", clusterKey)
	Expect(pools.NodePools).NotTo(BeEmpty(), "cluster %s fixture needs an existing node pool", clusterKey)
	selected := pools.NodePools[0]
	for _, pool := range pools.NodePools[1:] {
		if pool.ID < selected.ID {
			selected = pool
		}
	}
	return selected
}

// existingFixtureNodePoolID returns the ID of the pool existingFixtureNodePool selects.
func existingFixtureNodePoolID(cli *rosacli.Client, clusterKey string) string {
	GinkgoHelper()
	return existingFixtureNodePool(cli, clusterKey).ID
}

// eventuallyClusterTags polls OCM for the cluster's customer tags.
func eventuallyClusterTags(runtime *rosa.Runtime, clusterKey string) AsyncAssertion {
	return Eventually(func() (map[string]string, error) {
		return runtime.OCMClient.GetClusterUserTags(clusterKey)
	}, constants.Day2TagOCMTimeout, constants.Day2TagOCMPoll)
}

// eventuallyPoolTags polls OCM for a node pool's customer tags, inherited ones included.
func eventuallyPoolTags(runtime *rosa.Runtime, clusterKey, poolID string) AsyncAssertion {
	return Eventually(func() (map[string]string, error) {
		return runtime.OCMClient.GetNodePoolUserTags(clusterKey, poolID)
	}, constants.Day2TagOCMTimeout, constants.Day2TagOCMPoll)
}

// eventuallyPoolOverrides polls OCM for the customer tags a node pool sets itself,
// with the tags it only inherits from the cluster removed.
func eventuallyPoolOverrides(runtime *rosa.Runtime, clusterKey, poolID string,
	clusterTags map[string]string) AsyncAssertion {
	return Eventually(func() (map[string]string, error) {
		current, err := runtime.OCMClient.GetNodePoolUserTags(clusterKey, poolID)
		return tagging.PoolOverrides(clusterTags, current), err
	}, constants.Day2TagOCMTimeout, constants.Day2TagOCMPoll)
}
