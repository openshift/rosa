// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package clusterautoscaler

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestClusterAutoscaler(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "internal/cli/clusterautoscaler Suite")
}
