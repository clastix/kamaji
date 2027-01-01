// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package handlers

import (
	"context"
	"fmt"
	"slices"

	"gomodules.xyz/jsonpatch/v2"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
	"github.com/clastix/kamaji/internal/webhook/utils"
)

type TenantControlPlaneDataStore struct {
	Client client.Client
}

func (t TenantControlPlaneDataStore) OnCreate(object runtime.Object) AdmissionResponse {
	return func(ctx context.Context, _ admission.Request) ([]jsonpatch.JsonPatchOperation, error) {
		tcp := object.(*kamajiv1alpha1.TenantControlPlane) //nolint:forcetypeassert

		if err := t.checkClaims(ctx, tcp, nil); err != nil {
			return nil, err
		}

		if tcp.Spec.DataStore != "" {
			return nil, t.check(ctx, tcp.Spec.DataStore)
		}

		return nil, t.checkDataStoreOverrides(ctx, tcp)
	}
}

func (t TenantControlPlaneDataStore) OnDelete(runtime.Object) AdmissionResponse {
	return utils.NilOp()
}

func (t TenantControlPlaneDataStore) OnUpdate(object runtime.Object, oldObject runtime.Object) AdmissionResponse {
	return func(ctx context.Context, _ admission.Request) ([]jsonpatch.JsonPatchOperation, error) {
		tcp := object.(*kamajiv1alpha1.TenantControlPlane) //nolint:forcetypeassert

		if err := t.checkClaims(ctx, tcp, oldObject.(*kamajiv1alpha1.TenantControlPlane)); err != nil { //nolint:forcetypeassert
			return nil, err
		}

		if tcp.Spec.DataStore != "" {
			return nil, t.check(ctx, tcp.Spec.DataStore)
		}

		return nil, nil
	}
}

// checkClaims rejects the references to a DataStore claimed by another Tenant Control Plane.
// Upon update only the new references are checked: an instance already referring to one must still be
// editable, e.g. to remove its finalizers.
func (t TenantControlPlaneDataStore) checkClaims(ctx context.Context, tcp, oldTCP *kamajiv1alpha1.TenantControlPlane) error {
	var known []string
	if oldTCP != nil {
		known = oldTCP.ReferencedDataStores()
	}

	for _, name := range tcp.ReferencedDataStores() {
		if slices.Contains(known, name) {
			continue
		}

		var ds kamajiv1alpha1.DataStore
		if err := t.Client.Get(ctx, types.NamespacedName{Name: name}, &ds); err != nil {
			if k8serrors.IsNotFound(err) {
				continue
			}

			return fmt.Errorf("an unexpected error occurred upon Tenant Control Plane DataStore claim check, %w", err)
		}

		if claim := ds.Status.ClaimedBy; ds.IsSingleTenant() && claim != nil && !claim.IsHeldBy(tcp) {
			return fmt.Errorf("%s DataStore supports a single Tenant Control Plane, and it's already in use", name)
		}
	}

	return nil
}

func (t TenantControlPlaneDataStore) check(ctx context.Context, dataStoreName string) error {
	if err := t.Client.Get(ctx, types.NamespacedName{Name: dataStoreName}, &kamajiv1alpha1.DataStore{}); err != nil {
		if k8serrors.IsNotFound(err) {
			return fmt.Errorf("%s DataStore does not exist", dataStoreName)
		}

		return fmt.Errorf("an unexpected error occurred upon Tenant Control Plane DataStore check, %w", err)
	}

	return nil
}

func (t TenantControlPlaneDataStore) checkDataStoreOverrides(ctx context.Context, tcp *kamajiv1alpha1.TenantControlPlane) error {
	overrideCheck := make(map[string]struct{}, 0)
	for _, ds := range tcp.Spec.DataStoreOverrides {
		if _, exists := overrideCheck[ds.Resource]; !exists {
			overrideCheck[ds.Resource] = struct{}{}
		} else {
			return fmt.Errorf("duplicate resource override in Spec.DataStoreOverrides")
		}
		if err := t.check(ctx, ds.DataStore); err != nil {
			return err
		}
	}

	return nil
}
