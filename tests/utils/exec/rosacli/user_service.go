// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package rosacli

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/openshift/rosa/tests/utils/config"
	"github.com/openshift/rosa/tests/utils/helper"
	. "github.com/openshift/rosa/tests/utils/log"
)

const (
	// adminIDPType is the type `rosa list idp` reports for the admin's provider.
	adminIDPType = "HTPasswd"
	// adminUserPresentMessage and adminUserAbsentMessage are what `rosa describe admin`
	// prints when the admin user is, and is not, on the cluster.
	adminUserPresentMessage = "there is 'cluster-admin' user on cluster"
	adminUserAbsentMessage  = "there is no 'cluster-admin' user on cluster"
)

type UserService interface {
	ResourcesCleaner

	ListUsers(clusterID string) (GroupUserList, bytes.Buffer, error)
	ReflectUsersList(result bytes.Buffer) (gul GroupUserList, err error)
	RevokeUser(clusterID string, role string, user string, flags ...string) (bytes.Buffer, error)
	GrantUser(clusterID string, role string, user string, flags ...string) (bytes.Buffer, error)
	CreateAdmin(clusterID string) (bytes.Buffer, error)
	DescribeAdmin(clusterID string) (bytes.Buffer, error)
	DeleteAdmin(clusterID string) (bytes.Buffer, error)
}

type userService struct {
	ResourcesService

	usersGranted map[string][]*userRole
	adminCreated []string
}

type userRole struct {
	user string
	role string
}

func NewUserService(client *Client) UserService {
	return &userService{
		ResourcesService: ResourcesService{
			client: client,
		},
		usersGranted: make(map[string][]*userRole),
	}
}

// Struct for the 'rosa list users' output
type GroupUser struct {
	ID     string `json:"ID,omitempty"`
	Groups string `json:"GROUPS,omitempty"`
}
type GroupUserList struct {
	GroupUsers []GroupUser `json:"GroupUsers,omitempty"`
}

// Grant user
func (us *userService) GrantUser(
	clusterID string, role string, user string, flags ...string) (output bytes.Buffer, err error) {
	output, err = us.client.Runner.
		Cmd("grant", "user", role).
		CmdFlags(append(flags, "-c", clusterID, "--user", user)...).
		Run()
	if err == nil {
		createdUserRole := &userRole{
			user: user,
			role: role,
		}
		us.usersGranted[clusterID] = append(us.usersGranted[clusterID], createdUserRole)
	}
	return
}

// Revoke user
func (us *userService) RevokeUser(
	clusterID string, role string, user string, flags ...string) (output bytes.Buffer, err error) {
	output, err = us.client.Runner.
		Cmd("revoke", "user", role).
		CmdFlags(append(flags, "-y", "-c", clusterID, "--user", user)...).
		Run()
	if err == nil {
		var newRoles []*userRole
		for _, createdUserRole := range us.usersGranted[clusterID] {
			if createdUserRole.user != user || createdUserRole.role != role {
				newRoles = append(newRoles, createdUserRole)
			}
		}
		us.usersGranted[clusterID] = newRoles
	}
	return
}

// List users
func (us *userService) ListUsers(clusterID string) (GroupUserList, bytes.Buffer, error) {
	listUsers := us.client.Runner.
		Cmd("list", "users").
		CmdFlags("-c", clusterID)
	output, err := listUsers.Run()
	if err != nil {
		return GroupUserList{}, output, err
	}
	gul, err := us.ReflectUsersList(output)
	return gul, output, err
}

// Pasrse the result of 'rosa list user' to  []*GroupUser struct
func (us *userService) ReflectUsersList(result bytes.Buffer) (gul GroupUserList, err error) {
	gul = GroupUserList{}
	theMap := us.client.Parser.TableData.Input(result).Parse().Output()
	for _, userItem := range theMap {
		user := &GroupUser{}
		err = MapStructure(userItem, user)
		if err != nil {
			return
		}
		gul.GroupUsers = append(gul.GroupUsers, *user)
	}
	return gul, err
}

// Get specified user by user name
func (gl GroupUserList) User(userName string) (user GroupUser, err error) {
	for _, userItem := range gl.GroupUsers {
		if userItem.ID == userName {
			user = userItem
			return
		}
	}
	return
}

// Create admin
// The command adds the cluster-admin user and then mutates the cluster-admin IDP, so
// a Classic cluster still applying a previous IDP update answers with a
// CLUSTERS-MGMT-409. The CLI reverts the user it added when the IDP step fails, so the
// conflict normally leaves nothing behind and the command is safe to repeat until that
// update has settled. Only when that revert fails as well does the user survive, and
// the next attempt then reports that the cluster already has the user instead of the
// conflict.
func (us *userService) CreateAdmin(clusterID string) (output bytes.Buffer, err error) {
	output, err = config.RetryOnIDPConflict(
		fmt.Sprintf("rosa create admin on cluster '%s'", clusterID),
		func() (bytes.Buffer, error) {
			return us.client.Runner.
				Cmd("create", "admin").
				CmdFlags("-c", clusterID, "-y").
				Run()
		})
	if err == nil {
		us.adminCreated = helper.AppendToStringSliceIfNotExist(us.adminCreated, clusterID)
		Logger.Infof("Add admin to Cluster %v", clusterID)
		Logger.Infof("Admin created =  %v", us.adminCreated)
	}
	return
}

// describe admin
func (us *userService) DescribeAdmin(clusterID string) (bytes.Buffer, error) {
	describeAdmin := us.client.Runner.
		Cmd("describe", "admin").
		CmdFlags("-c", clusterID)

	return describeAdmin.Run()
}

// adminDeletionCommands are the CLI calls the delete admin flow needs. They are a
// struct of functions so the recovery can be unit tested against a fake runner.
type adminDeletionCommands struct {
	deleteAdmin   func() (bytes.Buffer, error)
	listIDPs      func() (IDPList, bytes.Buffer, error)
	describeAdmin func() (bytes.Buffer, error)
	deleteIDPOnce func() (bytes.Buffer, error)
}

// delete admin
// Retried on the same Classic IDP lease conflict as CreateAdmin, and with one extra
// step, because this command has no safety net: it removes the cluster-admin user from
// its group before it mutates the IDP and never reverts that removal. A conflict on the
// IDP step therefore leaves the deletion half finished, and every later attempt stops
// with "does not exist on group 'cluster-admins'" rather than the conflict. Repeating
// the command alone can never get past that, and the membership cannot be restored
// either, since `rosa grant user` rejects the reserved cluster-admin username. So the
// retry finishes the deletion instead, by removing the 'cluster-admin' identity
// provider that still holds the user, which is the state this command reaches by itself
// once that provider has no users left, and the recovery then confirms the admin is
// really gone. The returned output carries both commands' messages, so assert on
// config.AdminDeletionReported rather than one fixed line.
func (us *userService) DeleteAdmin(clusterID string) (output bytes.Buffer, err error) {
	output, err = deleteAdminWithIDPRecovery(clusterID, adminDeletionCommands{
		deleteAdmin: func() (bytes.Buffer, error) {
			return us.client.Runner.
				Cmd("delete", "admin").
				CmdFlags("-c", clusterID, "-y").
				Run()
		},
		listIDPs: func() (IDPList, bytes.Buffer, error) {
			return us.client.IDP.ListIDP(clusterID)
		},
		describeAdmin: func() (bytes.Buffer, error) {
			return us.DescribeAdmin(clusterID)
		},
		// A single attempt on purpose: IDPService.DeleteIDP retries on its own budget,
		// which nested inside the delete admin retry could run past the shared deadline.
		deleteIDPOnce: func() (bytes.Buffer, error) {
			return us.client.Runner.
				Cmd("delete", "idp", config.ClusterAdminIDPName).
				CmdFlags("-c", clusterID, "-y").
				Run()
		},
	})
	us.recordAdminDeletion(clusterID, err)
	return
}

// recordAdminDeletion stops tracking the cluster's admin only once the deletion really
// succeeded, so a cluster whose cleanup is incomplete stays in adminCreated and is
// retried by CleanResources.
func (us *userService) recordAdminDeletion(clusterID string, err error) {
	if err == nil {
		us.adminCreated = helper.RemoveFromStringSlice(us.adminCreated, clusterID)
	}
}

func deleteAdminWithIDPRecovery(clusterID string, commands adminDeletionCommands) (bytes.Buffer, error) {
	return config.RetryOnIDPConflictWithAdminRecovery(
		fmt.Sprintf("rosa delete admin on cluster '%s'", clusterID),
		clusterID,
		commands.deleteAdmin,
		func() (bool, string) { return clusterAdminIDPSafeToDelete(commands) },
		func() (bytes.Buffer, error) { return deleteClusterAdminIDPAndVerify(clusterID, commands) },
	)
}

// deleteClusterAdminIDPAndVerify removes the 'cluster-admin' identity provider and then
// confirms the admin is actually gone.
//
// The confirmation matters because `rosa describe admin` reports an admin found in any
// HTPasswd identity provider, not only the reserved one, so no check made before the
// deletion can say which provider holds the user. Asking again afterwards can: if the
// admin is still reported, another provider holds it, this deletion did not finish the
// job, and saying so is better than reporting a success that leaves the cluster dirty.
func deleteClusterAdminIDPAndVerify(clusterID string, commands adminDeletionCommands) (bytes.Buffer, error) {
	output, err := commands.deleteIDPOnce()
	if err != nil {
		return output, err
	}

	describeOutput, err := commands.describeAdmin()
	if err != nil {
		return output, fmt.Errorf(
			"deleted the '%s' identity provider on cluster '%s', but the admin could not be described "+
				"to confirm it is gone: %w",
			config.ClusterAdminIDPName, clusterID, err)
	}
	if adminUserReportedPresent(describeOutput) {
		return output, fmt.Errorf(
			"deleted the '%s' identity provider on cluster '%s', but the admin user is still reported, so "+
				"another HTPasswd identity provider holds it and the cleanup is incomplete",
			config.ClusterAdminIDPName, clusterID)
	}
	return output, nil
}

// clusterAdminIDPSafeToDelete reports whether deleting the 'cluster-admin' identity
// provider is a reasonable way to finish the deletion.
//
// The CLI has no command that lists the users of one HTPasswd identity provider, so
// "holds no other users" cannot be queried directly. It holds by construction instead:
// the name is reserved, `rosa create idp` refuses it, and no `rosa edit idp` command
// exists, so only `rosa create admin` can create that provider and only with the
// cluster-admin user in it. What is checked here is:
//
//   - `rosa list idp` shows exactly one provider named 'cluster-admin', of type
//     HTPasswd. Any other count, or another type, means this is not the provider the
//     admin flow created.
//   - `rosa describe admin` still reports an admin user. This only says some HTPasswd
//     provider still holds one, not which: the command searches every HTPasswd provider
//     for backward compatibility. It is used here just to confirm there is still
//     something to finish, and the deletion is checked afterwards by asking again.
//
// Anything unproven is treated as unsafe, so the caller reports the original error.
func clusterAdminIDPSafeToDelete(commands adminDeletionCommands) (bool, string) {
	idpList, _, err := commands.listIDPs()
	if err != nil {
		return false, fmt.Sprintf("the identity provider list could not be read: %v", err)
	}

	matches := 0
	for _, idp := range idpList.IDPs {
		if idp.Name != config.ClusterAdminIDPName {
			continue
		}
		matches++
		if !strings.EqualFold(idp.Type, adminIDPType) {
			return false, fmt.Sprintf(
				"the '%s' identity provider is of type '%s' rather than %s",
				config.ClusterAdminIDPName, idp.Type, adminIDPType)
		}
	}
	switch {
	case matches == 0:
		return false, fmt.Sprintf(
			"no '%s' identity provider exists, so the admin is not held by one this flow created",
			config.ClusterAdminIDPName)
	case matches > 1:
		return false, fmt.Sprintf(
			"%d identity providers are named '%s', so the one holding the admin is ambiguous",
			matches, config.ClusterAdminIDPName)
	}

	describeOutput, err := commands.describeAdmin()
	if err != nil {
		return false, fmt.Sprintf("the admin could not be described: %v", err)
	}
	if !adminUserReportedPresent(describeOutput) {
		return false, "the admin user is no longer reported on the cluster, so there is nothing left to remove"
	}
	return true, ""
}

// adminUserReportedPresent reports whether `rosa describe admin` says the admin user is
// still on the cluster. The absent message contains the present one as a substring, so
// it is ruled out first.
func adminUserReportedPresent(output bytes.Buffer) bool {
	normalized := strings.ToLower(strings.Join(strings.Fields(output.String()), " "))
	if strings.Contains(normalized, adminUserAbsentMessage) {
		return false
	}
	return strings.Contains(normalized, adminUserPresentMessage)
}

func (us *userService) CleanResources(clusterID string) (errors []error) {
	if helper.SliceContains(us.adminCreated, clusterID) {
		Logger.Infof("Remove remaining admin")
		if _, err := us.DeleteAdmin(clusterID); err != nil {
			errors = append(errors, err)
		}
	}

	var ugsToDel []*userRole
	ugsToDel = append(ugsToDel, us.usersGranted[clusterID]...)
	for _, grantedUserRole := range ugsToDel {
		Logger.Infof("Remove remaining granted user '%s' with role '%s'", grantedUserRole.user, grantedUserRole.role)
		_, err := us.RevokeUser(clusterID, grantedUserRole.role, grantedUserRole.user)
		if err != nil {
			errors = append(errors, err)
		}
	}

	return
}
