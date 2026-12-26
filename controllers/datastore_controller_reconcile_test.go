// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package controllers

import (
	"slices"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/workqueue"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
)

func TestDataStoreReconcileValidConditionObservesCurrentGeneration(t *testing.T) {
	t.Parallel()

	scheme := runtime.NewScheme()
	if err := kamajiv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("failed adding kamaji scheme: %v", err)
	}

	ds := &kamajiv1alpha1.DataStore{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "primary",
			Generation: 2,
			Finalizers: []string{kamajiv1alpha1.DataStoreTCPFinalizer},
		},
		Spec: kamajiv1alpha1.DataStoreSpec{Driver: kamajiv1alpha1.KinePostgreSQLDriver},
		Status: kamajiv1alpha1.DataStoreStatus{
			ObservedGeneration: 1,
			Conditions: []metav1.Condition{{
				Type:               kamajiv1alpha1.DataStoreConditionValidType,
				Status:             metav1.ConditionUnknown,
				ObservedGeneration: 1,
				Reason:             "MissingCondition",
			}},
		},
	}

	indexer := &kamajiv1alpha1.TenantControlPlaneStatusDataStore{}
	cl := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(ds).
		WithStatusSubresource(ds).
		WithIndex(indexer.Object(), indexer.Field(), indexer.ExtractValue()).
		Build()

	r := &DataStore{
		Client: cl,
	}

	if _, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: types.NamespacedName{Name: "primary"}}); err != nil {
		t.Fatalf("Reconcile returned error: %v", err)
	}

	var got kamajiv1alpha1.DataStore
	if err := cl.Get(t.Context(), types.NamespacedName{Name: "primary"}, &got); err != nil {
		t.Fatalf("failed getting DataStore: %v", err)
	}

	condition := meta.FindStatusCondition(got.Status.Conditions, kamajiv1alpha1.DataStoreConditionValidType)
	if condition == nil || condition.Status != metav1.ConditionTrue {
		t.Fatalf("expected a true Valid condition, got %+v", condition)
	}
	if condition.ObservedGeneration != got.Generation {
		t.Fatalf("expected Valid condition observedGeneration %d, got %d", got.Generation, condition.ObservedGeneration)
	}
}

func TestDataStoreReconcileTracksOverrideAndSpecReferences(t *testing.T) {
	t.Parallel()

	scheme := runtime.NewScheme()
	if err := kamajiv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("failed adding kamaji scheme: %v", err)
	}

	ds := &kamajiv1alpha1.DataStore{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "exclusive-etcd",
			Generation: 1,
			Finalizers: []string{kamajiv1alpha1.DataStoreTCPFinalizer},
		},
		Spec: kamajiv1alpha1.DataStoreSpec{Driver: kamajiv1alpha1.KinePostgreSQLDriver},
		Status: kamajiv1alpha1.DataStoreStatus{
			Conditions: []metav1.Condition{{
				Type:   kamajiv1alpha1.DataStoreConditionValidType,
				Status: metav1.ConditionTrue,
				Reason: "DataStoreIsValid",
			}},
		},
	}

	overrideTCP := &kamajiv1alpha1.TenantControlPlane{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ns-a", Name: "tenant-a"},
		Spec: kamajiv1alpha1.TenantControlPlaneSpec{
			DataStore: "shared-etcd",
			DataStoreOverrides: []kamajiv1alpha1.DataStoreOverride{{
				Resource:  "/events",
				DataStore: "exclusive-etcd",
			}},
		},
		Status: kamajiv1alpha1.TenantControlPlaneStatus{
			Storage: kamajiv1alpha1.StorageStatus{
				DataStoreName: "shared-etcd",
			},
		},
	}

	pendingSpecTCP := &kamajiv1alpha1.TenantControlPlane{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ns-b", Name: "tenant-b"},
		Spec: kamajiv1alpha1.TenantControlPlaneSpec{
			DataStore: "exclusive-etcd",
		},
	}

	indexer := &kamajiv1alpha1.TenantControlPlaneStatusDataStore{}
	cl := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(ds, overrideTCP, pendingSpecTCP).
		WithStatusSubresource(ds).
		WithIndex(indexer.Object(), indexer.Field(), indexer.ExtractValue()).
		Build()

	triggerCh := make(chan event.GenericEvent, 4)
	r := &DataStore{
		Client:                    cl,
		TenantControlPlaneTrigger: triggerCh,
	}

	if _, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: types.NamespacedName{Name: "exclusive-etcd"}}); err != nil {
		t.Fatalf("Reconcile returned error: %v", err)
	}

	var got kamajiv1alpha1.DataStore
	if err := cl.Get(t.Context(), types.NamespacedName{Name: "exclusive-etcd"}, &got); err != nil {
		t.Fatalf("failed getting DataStore: %v", err)
	}

	want := []string{"ns-a/tenant-a", "ns-b/tenant-b"}
	if len(got.Status.UsedBy) != len(want) || got.Status.UsedBy[0] != want[0] || got.Status.UsedBy[1] != want[1] {
		t.Fatalf("expected status.usedBy %v, got %v", want, got.Status.UsedBy)
	}

	triggered := map[string]bool{}
	for range 2 {
		select {
		case ev := <-triggerCh:
			triggered[ev.Object.GetNamespace()+"/"+ev.Object.GetName()] = true
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for cascading trigger events, got %v", triggered)
		}
	}
	if !triggered["ns-a/tenant-a"] || !triggered["ns-b/tenant-b"] {
		t.Fatalf("expected cascading trigger for both tenants, got %v", triggered)
	}
}

func TestDataStoreReconcileBlocksDeletionWhenUsedByOverride(t *testing.T) {
	t.Parallel()

	scheme := runtime.NewScheme()
	if err := kamajiv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("failed adding kamaji scheme: %v", err)
	}

	now := metav1.Now()
	ds := &kamajiv1alpha1.DataStore{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "override-etcd",
			Generation:        1,
			DeletionTimestamp: &now,
			Finalizers:        []string{kamajiv1alpha1.DataStoreTCPFinalizer},
		},
		Spec: kamajiv1alpha1.DataStoreSpec{Driver: kamajiv1alpha1.KinePostgreSQLDriver},
	}

	overrideTCP := &kamajiv1alpha1.TenantControlPlane{
		ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "tenant-a"},
		Spec: kamajiv1alpha1.TenantControlPlaneSpec{
			DataStore: "shared-etcd",
			DataStoreOverrides: []kamajiv1alpha1.DataStoreOverride{{
				Resource:  "/events",
				DataStore: "override-etcd",
			}},
		},
		Status: kamajiv1alpha1.TenantControlPlaneStatus{
			Storage: kamajiv1alpha1.StorageStatus{
				DataStoreName: "shared-etcd",
			},
		},
	}

	indexer := &kamajiv1alpha1.TenantControlPlaneStatusDataStore{}
	cl := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(ds, overrideTCP).
		WithStatusSubresource(ds).
		WithIndex(indexer.Object(), indexer.Field(), indexer.ExtractValue()).
		Build()

	r := &DataStore{Client: cl}

	if _, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: types.NamespacedName{Name: "override-etcd"}}); err != nil {
		t.Fatalf("Reconcile returned error: %v", err)
	}

	var got kamajiv1alpha1.DataStore
	if err := cl.Get(t.Context(), types.NamespacedName{Name: "override-etcd"}, &got); err != nil {
		t.Fatalf("expected DataStore to remain protected from deletion, got error: %v", err)
	}
	if !controllerutil.ContainsFinalizer(&got, kamajiv1alpha1.DataStoreTCPFinalizer) {
		t.Fatalf("expected finalizer %s to remain while referenced by dataStoreOverrides", kamajiv1alpha1.DataStoreTCPFinalizer)
	}
	cond := meta.FindStatusCondition(got.Status.Conditions, kamajiv1alpha1.DataStoreConditionAllowedDeletionType)
	if cond == nil || cond.Status != metav1.ConditionFalse {
		t.Fatalf("expected AllowedDeletion=False, got %+v", cond)
	}
}

type recordingQueue struct {
	workqueue.TypedRateLimitingInterface[reconcile.Request]
	items []reconcile.Request
}

func (q *recordingQueue) AddRateLimited(item reconcile.Request) {
	q.items = append(q.items, item)
}

func TestEnqueueDataStoreRequestsIncludesSpecAndOverrides(t *testing.T) {
	t.Parallel()

	queue := &recordingQueue{}

	tcp := &kamajiv1alpha1.TenantControlPlane{
		Spec: kamajiv1alpha1.TenantControlPlaneSpec{
			DataStore: "spec-ds",
			DataStoreOverrides: []kamajiv1alpha1.DataStoreOverride{
				{Resource: "/events", DataStore: "override-events"},
				{Resource: "/leases", DataStore: "override-events"},
				{Resource: "/secrets", DataStore: "override-secrets"},
			},
		},
		Status: kamajiv1alpha1.TenantControlPlaneStatus{
			Storage: kamajiv1alpha1.StorageStatus{
				DataStoreName: "status-ds",
			},
		},
	}

	enqueueDataStoreRequests(tcp, queue)

	got := make([]string, 0, len(queue.items))
	for _, item := range queue.items {
		got = append(got, item.Name)
	}

	slices.Sort(got)

	want := []string{"override-events", "override-secrets", "spec-ds", "status-ds"}
	if !slices.Equal(got, want) {
		t.Fatalf("expected enqueued datastores %v, got %v", want, got)
	}
}

func TestDataStoreReconcileOwnerAnnotationLifecycle(t *testing.T) {
	t.Parallel()

	scheme := runtime.NewScheme()
	if err := kamajiv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("failed adding kamaji scheme: %v", err)
	}

	t.Run("releases owner annotation when owning tenant is deleted", func(t *testing.T) {
		t.Parallel()

		ds := &kamajiv1alpha1.DataStore{
			ObjectMeta: metav1.ObjectMeta{
				Name:       "exclusive-etcd",
				Generation: 1,
				Finalizers: []string{kamajiv1alpha1.DataStoreTCPFinalizer},
				Annotations: map[string]string{
					kamajiv1alpha1.DataStoreOwnerAnnotation: "default/tenant-a",
				},
			},
			Spec: kamajiv1alpha1.DataStoreSpec{Driver: kamajiv1alpha1.KinePostgreSQLDriver},
		}

		indexer := &kamajiv1alpha1.TenantControlPlaneStatusDataStore{}
		cl := fake.NewClientBuilder().
			WithScheme(scheme).
			WithObjects(ds).
			WithStatusSubresource(ds).
			WithIndex(indexer.Object(), indexer.Field(), indexer.ExtractValue()).
			Build()

		r := &DataStore{Client: cl, APIReader: cl}
		if _, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: types.NamespacedName{Name: "exclusive-etcd"}}); err != nil {
			t.Fatalf("Reconcile returned error: %v", err)
		}

		var got kamajiv1alpha1.DataStore
		if err := cl.Get(t.Context(), types.NamespacedName{Name: "exclusive-etcd"}, &got); err != nil {
			t.Fatalf("failed getting DataStore: %v", err)
		}

		if _, exists := got.Annotations[kamajiv1alpha1.DataStoreOwnerAnnotation]; exists {
			t.Fatalf("expected owner annotation to be cleared, got %v", got.Annotations)
		}
	})

	t.Run("preserves owner annotation when APIReader confirms owner still references datastore", func(t *testing.T) {
		t.Parallel()

		ds := &kamajiv1alpha1.DataStore{
			ObjectMeta: metav1.ObjectMeta{
				Name:       "exclusive-etcd",
				Generation: 1,
				Finalizers: []string{kamajiv1alpha1.DataStoreTCPFinalizer},
				Annotations: map[string]string{
					kamajiv1alpha1.DataStoreOwnerAnnotation: "default/tenant-a",
				},
			},
			Spec: kamajiv1alpha1.DataStoreSpec{Driver: kamajiv1alpha1.KinePostgreSQLDriver},
			Status: kamajiv1alpha1.DataStoreStatus{
				Conditions: []metav1.Condition{{
					Type:   kamajiv1alpha1.DataStoreConditionValidType,
					Status: metav1.ConditionTrue,
					Reason: "DataStoreIsValid",
				}},
			},
		}

		ownerTCP := &kamajiv1alpha1.TenantControlPlane{
			ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "tenant-a"},
			Spec: kamajiv1alpha1.TenantControlPlaneSpec{
				DataStore: "shared-etcd",
				DataStoreOverrides: []kamajiv1alpha1.DataStoreOverride{{
					Resource:  "/events",
					DataStore: "exclusive-etcd",
				}},
			},
		}

		indexer := &kamajiv1alpha1.TenantControlPlaneStatusDataStore{}
		// Cached client does not have ownerTCP indexed yet, while live APIReader does.
		cachedClient := fake.NewClientBuilder().
			WithScheme(scheme).
			WithObjects(ds).
			WithStatusSubresource(ds).
			WithIndex(indexer.Object(), indexer.Field(), indexer.ExtractValue()).
			Build()
		liveReader := fake.NewClientBuilder().
			WithScheme(scheme).
			WithObjects(ds, ownerTCP).
			Build()

		r := &DataStore{Client: cachedClient, APIReader: liveReader}
		if _, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: types.NamespacedName{Name: "exclusive-etcd"}}); err != nil {
			t.Fatalf("Reconcile returned error: %v", err)
		}

		var got kamajiv1alpha1.DataStore
		if err := cachedClient.Get(t.Context(), types.NamespacedName{Name: "exclusive-etcd"}, &got); err != nil {
			t.Fatalf("failed getting DataStore: %v", err)
		}

		if got.Annotations[kamajiv1alpha1.DataStoreOwnerAnnotation] != "default/tenant-a" {
			t.Fatalf("expected owner annotation to be preserved, got %v", got.Annotations)
		}
	})
}
