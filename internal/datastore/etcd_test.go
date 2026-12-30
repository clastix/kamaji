// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package datastore

import (
	"context"
	"slices"
	"testing"

	"go.etcd.io/etcd/api/v3/authpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	etcdclient "go.etcd.io/etcd/client/v3"
)

// fakeEtcdAuth keeps users and roles in memory and answers like an etcd server does:
// adding a role twice fails, granting a permission or a role twice does not.
type fakeEtcdAuth struct {
	etcdclient.Auth

	roles map[string][]*authpb.Permission
	users map[string][]string
}

func (f *fakeEtcdAuth) RoleAdd(_ context.Context, name string) (*etcdclient.AuthRoleAddResponse, error) {
	if _, ok := f.roles[name]; ok {
		return nil, rpctypes.ErrGRPCRoleAlreadyExist
	}

	f.roles[name] = nil

	return &etcdclient.AuthRoleAddResponse{}, nil
}

func (f *fakeEtcdAuth) RoleGrantPermission(_ context.Context, name, key, rangeEnd string, permType etcdclient.PermissionType) (*etcdclient.AuthRoleGrantPermissionResponse, error) {
	if _, ok := f.roles[name]; !ok {
		return nil, rpctypes.ErrGRPCRoleNotFound
	}

	f.roles[name] = append(f.roles[name], &authpb.Permission{PermType: authpb.Permission_Type(permType), Key: []byte(key), RangeEnd: []byte(rangeEnd)})

	return &etcdclient.AuthRoleGrantPermissionResponse{}, nil
}

func (f *fakeEtcdAuth) RoleGet(_ context.Context, name string) (*etcdclient.AuthRoleGetResponse, error) {
	perms, ok := f.roles[name]
	if !ok {
		return nil, rpctypes.ErrGRPCRoleNotFound
	}

	return &etcdclient.AuthRoleGetResponse{Perm: perms}, nil
}

func (f *fakeEtcdAuth) UserGrantRole(_ context.Context, user, role string) (*etcdclient.AuthUserGrantRoleResponse, error) {
	roles, ok := f.users[user]
	if !ok {
		return nil, rpctypes.ErrGRPCUserNotFound
	}

	if _, ok = f.roles[role]; !ok && role != etcdRootRole {
		return nil, rpctypes.ErrGRPCRoleNotFound
	}

	if !slices.Contains(roles, role) {
		f.users[user] = append(roles, role)
	}

	return &etcdclient.AuthUserGrantRoleResponse{}, nil
}

func (f *fakeEtcdAuth) UserGet(_ context.Context, name string) (*etcdclient.AuthUserGetResponse, error) {
	roles, ok := f.users[name]
	if !ok {
		return nil, rpctypes.ErrGRPCUserNotFound
	}

	return &etcdclient.AuthUserGetResponse{Roles: roles}, nil
}

// A reconcile can add the tenant role and then fail, for example on a timeout, before the role
// is granted to the user. The next reconcile must finish the grant instead of failing for good
// with "role name already exists".
func TestEtcdGrantPrivilegesWhenRoleAlreadyExists(t *testing.T) {
	for _, exclusive := range []bool{false, true} {
		auth := &fakeEtcdAuth{
			roles: map[string][]*authpb.Permission{"tenant": nil},
			users: map[string][]string{"tenant": nil},
		}
		e := &EtcdClient{Client: &etcdclient.Client{Auth: auth}, Exclusive: exclusive}
		ctx := context.Background()

		exists, err := e.GrantPrivilegesExists(ctx, "tenant", "tenant")
		if err != nil || exists {
			t.Fatalf("exclusive=%v: GrantPrivilegesExists() = %v, %v, want false, nil", exclusive, exists, err)
		}

		if err = e.GrantPrivileges(ctx, "tenant", "tenant"); err != nil {
			t.Fatalf("exclusive=%v: GrantPrivileges() with a leftover role: %v", exclusive, err)
		}

		if exists, err = e.GrantPrivilegesExists(ctx, "tenant", "tenant"); err != nil || !exists {
			t.Fatalf("exclusive=%v: GrantPrivilegesExists() after the grant = %v, %v, want true, nil", exclusive, exists, err)
		}

		perms := auth.roles["tenant"]
		if len(perms) != 1 || string(perms[0].GetKey()) != "/tenant/" || string(perms[0].GetRangeEnd()) != "/tenant0" || perms[0].GetPermType() != authpb.READWRITE {
			t.Fatalf("exclusive=%v: role permissions = %v, want read-write on the /tenant/ prefix", exclusive, perms)
		}

		if got := slices.Contains(auth.users["tenant"], etcdRootRole); got != exclusive {
			t.Fatalf("exclusive=%v: user has the root role = %v", exclusive, got)
		}
	}
}
