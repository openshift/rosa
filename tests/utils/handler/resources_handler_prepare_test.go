// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package handler

import (
	"context"
	"sync/atomic"

	"github.com/aws/smithy-go"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/openshift/rosa/tests/utils/exec/rosacli"
	"github.com/openshift/rosa/tests/utils/helper"
)

var _ = Describe("waitForSubnetsVisible", func() {
	It("returns nil immediately for empty subnet list", func() {
		never := func(_ context.Context, _ []string) (int, error) {
			Fail("checker should not be called for empty list")
			return 0, nil
		}
		Expect(waitForSubnetsVisible(context.TODO(), nil, never)).To(Succeed())
		Expect(waitForSubnetsVisible(context.TODO(), []string{}, never)).To(Succeed())
	})

	It("succeeds when all subnets are found on first call", func() {
		checker := func(_ context.Context, ids []string) (int, error) {
			return len(ids), nil
		}
		Expect(waitForSubnetsVisible(context.TODO(), []string{"subnet-aaa", "subnet-bbb"}, checker)).To(Succeed())
	})

	It("retries on InvalidSubnetID.NotFound then succeeds", func() {
		var calls int32
		checker := func(_ context.Context, ids []string) (int, error) {
			n := atomic.AddInt32(&calls, 1)
			if n <= 2 {
				return 0, &smithy.GenericAPIError{
					Code:    "InvalidSubnetID.NotFound",
					Message: "subnet-aaa does not exist",
				}
			}
			return len(ids), nil
		}
		Expect(waitForSubnetsVisible(context.TODO(), []string{"subnet-aaa"}, checker)).To(Succeed())
		Expect(atomic.LoadInt32(&calls)).To(BeNumerically(">=", 3))
	})

	It("returns error for non-retryable failures", func() {
		checker := func(_ context.Context, _ []string) (int, error) {
			return 0, &smithy.GenericAPIError{Code: "InternalError", Message: "service unavailable"}
		}
		err := waitForSubnetsVisible(context.TODO(), []string{"subnet-aaa"}, checker)
		helper.ExpectErrorWithMessage(err, "describing shared subnets")
	})

	It("respects context cancellation", func() {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		checker := func(_ context.Context, _ []string) (int, error) {
			return 0, &smithy.GenericAPIError{
				Code:    "InvalidSubnetID.NotFound",
				Message: "not yet",
			}
		}
		err := waitForSubnetsVisible(ctx, []string{"subnet-aaa"}, checker)
		Expect(err).To(HaveOccurred())
	})
})

var _ = Describe("zStreamSourceCandidates", func() {
	versionList := func(rawVersions ...string) *rosacli.OpenShiftVersionTableList {
		versions := []*rosacli.OpenShiftVersionTableOutput{}
		for _, rawVersion := range rawVersions {
			versions = append(versions, &rosacli.OpenShiftVersionTableOutput{Version: rawVersion})
		}
		return &rosacli.OpenShiftVersionTableList{OpenShiftVersions: versions}
	}

	rawVersions := func(versions *rosacli.OpenShiftVersionTableList) []string {
		selected := []string{}
		for _, version := range versions.OpenShiftVersions {
			selected = append(selected, version.Version)
		}
		return selected
	}

	It("bounds a classic candidate to the supported major", func() {
		candidates, err := zStreamSourceCandidates(versionList("5.0.4", "4.20.3", "4.19.17"), false)

		Expect(err).ToNot(HaveOccurred())
		Expect(rawVersions(candidates)).To(Equal([]string{"4.20.3", "4.19.17"}))
	})

	It("keeps the whole catalog for a hosted control plane", func() {
		catalog := versionList("5.0.4", "4.20.3")

		candidates, err := zStreamSourceCandidates(catalog, true)

		Expect(err).ToNot(HaveOccurred())
		Expect(candidates).To(BeIdenticalTo(catalog))
	})

	It("returns no classic candidate when the catalog has none in the supported major", func() {
		candidates, err := zStreamSourceCandidates(versionList("5.0.4"), false)

		Expect(err).ToNot(HaveOccurred())
		Expect(candidates.OpenShiftVersions).To(BeEmpty())
	})

	It("reports a catalog version it cannot read instead of dropping it", func() {
		_, err := zStreamSourceCandidates(versionList("not-a-version"), false)

		Expect(err).To(HaveOccurred())
	})
})
