// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"context"

	"k8s.io/apimachinery/pkg/util/sets"
	controllerruntime "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	// TenantControlPlaneUsedDataStoreKey matches every DataStore returned by ReferencedDataStores,
	// not only the one in the status: the key is kept for compatibility.
	TenantControlPlaneUsedDataStoreKey = "status.storage.dataStoreName"
)

// ReferencedDataStores returns the deduplicated, sorted list of DataStore names
// referenced by the TenantControlPlane via its status, spec.dataStore, and
// spec.dataStoreOverrides.
func (in *TenantControlPlane) ReferencedDataStores() []string {
	names := sets.New[string]()
	if len(in.Status.Storage.DataStoreName) > 0 {
		names.Insert(in.Status.Storage.DataStoreName)
	}

	if len(in.Spec.DataStore) > 0 {
		names.Insert(in.Spec.DataStore)
	}

	for _, override := range in.Spec.DataStoreOverrides {
		if len(override.DataStore) > 0 {
			names.Insert(override.DataStore)
		}
	}

	return sets.List(names)
}

type TenantControlPlaneStatusDataStore struct{}

func (t *TenantControlPlaneStatusDataStore) Object() client.Object {
	return &TenantControlPlane{}
}

func (t *TenantControlPlaneStatusDataStore) Field() string {
	return TenantControlPlaneUsedDataStoreKey
}

func (t *TenantControlPlaneStatusDataStore) ExtractValue() client.IndexerFunc {
	return func(object client.Object) []string {
		tcp := object.(*TenantControlPlane) //nolint:forcetypeassert

		return tcp.ReferencedDataStores()
	}
}

func (t *TenantControlPlaneStatusDataStore) SetupWithManager(ctx context.Context, mgr controllerruntime.Manager) error {
	return mgr.GetFieldIndexer().IndexField(ctx, t.Object(), t.Field(), t.ExtractValue())
}
