// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package rosacli

import (
	"bytes"

	. "github.com/openshift/rosa/tests/utils/log"
)

type NetworkVerifierService interface {
	ResourcesCleaner
	CreateNetworkVerifierWithCluster(clusterID string, flags ...string) (bytes.Buffer, error)
	CreateNetworkVerifierWithSubnets(flags ...string) (bytes.Buffer, error)
	GetNetworkVerifierStatus(flags ...string) (bytes.Buffer, error)
	GetNetworkVerifierStatusNoWatch(flags ...string) (bytes.Buffer, error)
}

type networkVerifierService struct {
	ResourcesService

	nv map[string]string
}

func NewNetworkVerifierService(client *Client) NetworkVerifierService {
	return &networkVerifierService{
		ResourcesService: ResourcesService{
			client: client,
		},
		nv: make(map[string]string),
	}
}

func (nv *networkVerifierService) CreateNetworkVerifierWithCluster(
	clusterID string, flags ...string) (bytes.Buffer, error) {
	combflags := append([]string{"-c", clusterID}, flags...)
	createNetworkVerifier := nv.client.Runner.
		Cmd("verify", "network").
		CmdFlags(combflags...)

	return createNetworkVerifier.Run()
}

func (nv *networkVerifierService) CreateNetworkVerifierWithSubnets(flags ...string) (bytes.Buffer, error) {
	createNetworkVerifier := nv.client.Runner.
		Cmd("verify", "network").
		CmdFlags(flags...)

	return createNetworkVerifier.Run()
}

// GetNetworkVerifierStatus watches the given subnets until every one of them
// reaches a terminal state. The command blocks for as long as that takes and
// prints a subnet only once it has left `pending` or `running`.
func (nv *networkVerifierService) GetNetworkVerifierStatus(flags ...string) (bytes.Buffer, error) {
	return nv.verifyNetwork(append([]string{"--watch", "--status-only"}, flags...)...)
}

// GetNetworkVerifierStatusNoWatch reads the current state of the given subnets
// once and returns. Dropping `--watch` is the whole difference: the caller
// then owns the polling and can observe the intermediate `pending` and
// `running` states that the watching variant never prints.
func (nv *networkVerifierService) GetNetworkVerifierStatusNoWatch(flags ...string) (bytes.Buffer, error) {
	return nv.verifyNetwork(append([]string{"--status-only"}, flags...)...)
}

func (nv *networkVerifierService) verifyNetwork(flags ...string) (bytes.Buffer, error) {
	verifyNetwork := nv.client.Runner.
		Cmd("verify", "network").
		CmdFlags(flags...)

	return verifyNetwork.Run()
}

func (nv *networkVerifierService) CleanResources(clusterID string) (errors []error) {
	Logger.Debugf("Nothing to clean in NetworkVerifierService Service")
	return
}
