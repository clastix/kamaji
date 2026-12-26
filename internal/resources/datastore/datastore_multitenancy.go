// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package datastore

import (
	"context"
	"errors"
	"fmt"

	"github.com/prometheus/client_golang/prometheus"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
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
	// TODO(prometherion): remove the NATS case after multi-tenancy is implemented for NATS.
	if !isSingleTenantDataStore(m.DataStore.Spec) {
		return controllerutil.OperationResultNone, nil
	}

	if m.Client == nil {
		return controllerutil.OperationResultNone, errors.New("cannot verify single-tenant datastore ownership: client is nil")
	}

	reader := m.APIReader
	if reader == nil {
		reader = m.Client
	}

	var ds kamajiv1alpha1.DataStore
	if err := reader.Get(ctx, types.NamespacedName{Name: m.DataStore.GetName()}, &ds); err != nil {
		return controllerutil.OperationResultNone, fmt.Errorf("cannot retrieve datastore %q to verify ownership: %w", m.DataStore.GetName(), err)
	}

	if !isSingleTenantDataStore(ds.Spec) {
		return controllerutil.OperationResultNone, nil
	}

	self := tcp.Namespace + "/" + tcp.Name
	usedBy := sets.New[string](ds.Status.UsedBy...)
	owner := ds.Annotations[kamajiv1alpha1.DataStoreOwnerAnnotation]

	switch {
	case usedBy.Len() > 1:
		return controllerutil.OperationResultNone, singleTenantInUseError(ds.Spec)
	case usedBy.Len() == 1 && !usedBy.Has(self):
		return controllerutil.OperationResultNone, singleTenantInUseError(ds.Spec)
	case owner != "" && owner != self:
		return controllerutil.OperationResultNone, singleTenantInUseError(ds.Spec)
	case owner == self:
		return controllerutil.OperationResultNone, nil
	}

	if ds.Annotations == nil {
		ds.Annotations = map[string]string{}
	}

	ds.Annotations[kamajiv1alpha1.DataStoreOwnerAnnotation] = self

	if err := m.Client.Update(ctx, &ds); err != nil {
		return controllerutil.OperationResultNone, fmt.Errorf("cannot claim single-tenant datastore %q: %w", ds.GetName(), err)
	}

	return controllerutil.OperationResultNone, nil
}

func isSingleTenantDataStore(spec kamajiv1alpha1.DataStoreSpec) bool {
	return spec.Driver == kamajiv1alpha1.KineNatsDriver || spec.Exclusive
}

func singleTenantInUseError(spec kamajiv1alpha1.DataStoreSpec) error {
	if spec.Exclusive {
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
