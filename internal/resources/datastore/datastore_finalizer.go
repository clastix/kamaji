// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package datastore

import (
	"context"

	"sigs.k8s.io/controller-runtime/pkg/client"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
)

// Finalizer removes the datastore finalizer from the Tenant Control Plane.
// It runs after the tenant user, schema and data have been removed from every DataStore:
// the Tenant Control Plane is deleted, and any single-tenant DataStore claim released,
// only once no tenant user is left behind.
type Finalizer struct {
	Client client.Client
}

func (r *Finalizer) GetName() string {
	return "datastore-finalizer"
}

func (r *Finalizer) Define(context.Context, *kamajiv1alpha1.TenantControlPlane) error {
	return nil
}

func (r *Finalizer) Delete(ctx context.Context, tenantControlPlane *kamajiv1alpha1.TenantControlPlane) error {
	return removeDatastoreFinalizer(ctx, r.Client, tenantControlPlane)
}
