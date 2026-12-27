// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package datastore

import (
	"context"
	"errors"
	"fmt"

	"github.com/prometheus/client_golang/prometheus"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
	"github.com/clastix/kamaji/internal/resources"
)

type MultiTenancy struct {
	Client    client.Client
	APIReader client.Reader
	DataStore kamajiv1alpha1.DataStore
}

func (m *MultiTenancy) GetHistogram() prometheus.Histogram {
	multiTenancyCollector = resources.LazyLoadHistogramFromResource(multiTenancyCollector, m)

	return multiTenancyCollector
}

func (m *MultiTenancy) Define(context.Context, *kamajiv1alpha1.TenantControlPlane) error {
	return nil
}

func (m *MultiTenancy) ShouldCleanup(*kamajiv1alpha1.TenantControlPlane) bool {
	return false
}

func (m *MultiTenancy) CleanUp(context.Context, *kamajiv1alpha1.TenantControlPlane) (bool, error) {
	return false, nil
}

func (m *MultiTenancy) CreateOrUpdate(ctx context.Context, tcp *kamajiv1alpha1.TenantControlPlane) (controllerutil.OperationResult, error) {
	// If a NATS or exclusive Datastore is already used by a Tenant Control Plane
	// and a new one is reclaiming it, we need to stop it, since it's not allowed.
	if !m.DataStore.IsSingleTenant() {
		return controllerutil.OperationResultNone, nil
	}

	var ds kamajiv1alpha1.DataStore
	if err := m.APIReader.Get(ctx, types.NamespacedName{Name: m.DataStore.GetName()}, &ds); err != nil {
		return controllerutil.OperationResultNone, fmt.Errorf("cannot retrieve datastore %q to verify its ownership: %w", m.DataStore.GetName(), err)
	}

	if ds.Status.ClaimedBy.IsHeldBy(tcp) {
		return controllerutil.OperationResultNone, nil
	}

	if ds.Status.ClaimedBy != nil {
		return controllerutil.OperationResultNone, inUseError(ds)
	}

	if err := m.canClaim(ctx, ds, tcp); err != nil {
		return controllerutil.OperationResultNone, err
	}
	// Carrying the resource version, a concurrent claim, or status update, makes this fail with a conflict.
	patch := client.MergeFromWithOptions(ds.DeepCopy(), client.MergeFromWithOptimisticLock{})
	ds.Status.ClaimedBy = &kamajiv1alpha1.DataStoreClaim{Namespace: tcp.GetNamespace(), Name: tcp.GetName()}

	if err := m.Client.Status().Patch(ctx, &ds, patch); err != nil {
		return controllerutil.OperationResultNone, fmt.Errorf("cannot claim datastore %q: %w", ds.GetName(), err)
	}

	return controllerutil.OperationResultNone, nil
}

// canClaim decides if an unclaimed DataStore, such as a new one, one already in use before the claim was introduced,
// or one restored without its status, can be claimed by the given Tenant Control Plane.
// The DataStore status is not considered since updated asynchronously.
func (m *MultiTenancy) canClaim(ctx context.Context, ds kamajiv1alpha1.DataStore, tcp *kamajiv1alpha1.TenantControlPlane) error {
	var tcpList kamajiv1alpha1.TenantControlPlaneList
	if err := m.Client.List(ctx, &tcpList, client.MatchingFields{kamajiv1alpha1.TenantControlPlaneUsedDataStoreKey: ds.GetName()}); err != nil {
		return fmt.Errorf("cannot list the Tenant Control Planes using datastore %q: %w", ds.GetName(), err)
	}

	var others, othersStoring int

	for _, item := range tcpList.Items {
		if item.GetNamespace() == tcp.GetNamespace() && item.GetName() == tcp.GetName() {
			continue
		}

		others++

		if item.Status.Storage.DataStoreName == ds.GetName() {
			othersStoring++
		}
	}

	storing := tcp.Status.Storage.DataStoreName == ds.GetName()

	switch {
	case others == 0, storing && othersStoring == 0:
		return nil
	case !storing && othersStoring == 1:
		return inUseError(ds)
	default:
		return fmt.Errorf("datastore %q is unclaimed and referenced by several Tenant Control Planes, its owner must be selected manually", ds.GetName())
	}
}

func inUseError(ds kamajiv1alpha1.DataStore) error {
	if ds.Spec.Exclusive {
		return errors.New("the current datastore is exclusive and already in use")
	}

	return errors.New("NATS doesn't support multi-tenancy, the current datastore is already in use")
}

func (m *MultiTenancy) GetName() string {
	return "ds.multitenancy"
}

func (m *MultiTenancy) ShouldStatusBeUpdated(context.Context, *kamajiv1alpha1.TenantControlPlane) bool {
	return false
}

func (m *MultiTenancy) UpdateTenantControlPlaneStatus(context.Context, *kamajiv1alpha1.TenantControlPlane) error {
	return nil
}
