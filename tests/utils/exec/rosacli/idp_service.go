// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package rosacli

import (
	"bytes"
	"fmt"

	"github.com/openshift/rosa/tests/utils/config"
	"github.com/openshift/rosa/tests/utils/helper"
	. "github.com/openshift/rosa/tests/utils/log"
)

type IDPService interface {
	ResourcesCleaner

	ReflectIDPList(result bytes.Buffer) (idplist IDPList, err error)
	CreateIDP(clusterID string, idpName string, idflags ...string) (bytes.Buffer, error)
	ListIDP(clusterID string) (IDPList, bytes.Buffer, error)
	DeleteIDP(clusterID string, idpName string) (bytes.Buffer, error)
}

type idpService struct {
	ResourcesService

	idps map[string][]string
}

func NewIDPService(client *Client) IDPService {
	return &idpService{
		ResourcesService: ResourcesService{
			client: client,
		},
		idps: make(map[string][]string),
	}
}

// Struct for the 'rosa list idp' output
type IDP struct {
	Name    string `json:"NAME,omitempty"`
	Type    string `json:"TYPE,omitempty"`
	AuthURL string `json:"AUTH URL,omitempty"`
}
type IDPList struct {
	IDPs []IDP `json:"IDPs,omitempty"`
}

// Pasrse the result of 'rosa list idp' to the IDPList struct
func (is *idpService) ReflectIDPList(result bytes.Buffer) (idplist IDPList, err error) {
	idplist = IDPList{}
	theMap := is.client.Parser.TableData.Input(result).Parse().Output()
	for _, idpItem := range theMap {
		idp := &IDP{}
		err = MapStructure(idpItem, idp)
		if err != nil {
			return
		}
		idplist.IDPs = append(idplist.IDPs, *idp)
	}
	return idplist, err
}

// Check the idp with the name exists in the IDPLIST
func (idps IDPList) IsExist(idpName string) (existed bool) {
	existed = false
	for _, idp := range idps.IDPs {
		if idp.Name == idpName {
			existed = true
			break
		}
	}
	return
}

// Get specified machinepool by IDP NAME
func (idps IDPList) Idp(idpName string) (idp IDP) {
	for _, idp := range idps.IDPs {
		if idp.Name == idpName {
			return idp
		}
	}
	return
}

// Create idp
// Classic clusters reject an IDP mutation with a CLUSTERS-MGMT-409 while a previous
// IDP update is still being applied, so the command is retried until that update has
// settled.
func (is *idpService) CreateIDP(clusterID string, name string, flags ...string) (output bytes.Buffer, err error) {
	output, err = config.RetryOnIDPConflict(
		fmt.Sprintf("rosa create idp '%s' on cluster '%s'", name, clusterID),
		func() (bytes.Buffer, error) {
			return is.client.Runner.
				Cmd("create", "idp").
				CmdFlags(append(flags, "-c", clusterID, "--name", name)...).
				Run()
		})
	if err == nil {
		is.idps[clusterID] = append(is.idps[clusterID], name)
	}
	return
}

// Delete idp
// Retried on the IDP lease conflict for the same reason as CreateIDP.
func (is *idpService) DeleteIDP(clusterID string, idpName string) (output bytes.Buffer, err error) {
	output, err = config.RetryOnIDPConflict(
		fmt.Sprintf("rosa delete idp '%s' on cluster '%s'", idpName, clusterID),
		func() (bytes.Buffer, error) {
			return is.client.Runner.
				Cmd("delete", "idp", idpName).
				CmdFlags("-c", clusterID, "-y").
				Run()
		})
	if err == nil {
		is.idps[clusterID] = helper.RemoveFromStringSlice(is.idps[clusterID], idpName)
	}
	return
}

// list idp
func (is *idpService) ListIDP(clusterID string) (IDPList, bytes.Buffer, error) {
	listIDP := is.client.Runner.
		Cmd("list", "idp").
		CmdFlags("-c", clusterID)

	output, err := listIDP.Run()
	if err != nil {
		return IDPList{}, output, err
	}
	idpList, err := is.ReflectIDPList(output)
	return idpList, output, err
}

func (is *idpService) CleanResources(clusterID string) (errors []error) {
	var idpsToDel []string
	idpsToDel = append(idpsToDel, is.idps[clusterID]...)
	for _, idpName := range idpsToDel {
		Logger.Infof("Remove remaining idp '%s'", idpName)
		_, err := is.DeleteIDP(clusterID, idpName)
		if err != nil {
			errors = append(errors, err)
		}
	}

	return
}
