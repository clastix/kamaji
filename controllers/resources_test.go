// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package controllers

import (
	"context"
	"slices"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
	"github.com/clastix/kamaji/controllers/finalizers"
	"github.com/clastix/kamaji/internal/datastore"
	"github.com/clastix/kamaji/internal/resources"
	ds "github.com/clastix/kamaji/internal/resources/datastore"
	"github.com/clastix/kamaji/internal/resources/konnectivity"
)

type stubConnection struct {
	datastore.Connection
}

func (stubConnection) GetConnectionString() string { return "" }

func TestUsedDataStoreNames(t *testing.T) {
	t.Parallel()

	tcp := kamajiv1alpha1.TenantControlPlane{
		Spec: kamajiv1alpha1.TenantControlPlaneSpec{
			DataStore: "new-ds",
			DataStoreOverrides: []kamajiv1alpha1.DataStoreOverride{
				{Resource: "/events", DataStore: "events-ds"},
			},
		},
	}
	tcp.Status.Storage.DataStoreName = "current-ds"
	tcp.Status.Storage.UsedDataStores = []string{"old-ds", "current-ds"}

	want := []string{"current-ds", "events-ds", "new-ds", "old-ds"}
	if got := usedDataStoreNames(&tcp); !slices.Equal(got, want) {
		t.Fatalf("usedDataStoreNames() = %v, want %v", got, want)
	}
}

func TestGetDeletableResourcesCoversEveryUsedDataStore(t *testing.T) {
	t.Parallel()

	tcp := &kamajiv1alpha1.TenantControlPlane{
		ObjectMeta: metav1.ObjectMeta{Name: "tcp", Namespace: "default", Finalizers: []string{finalizers.DatastoreFinalizer}},
		Spec: kamajiv1alpha1.TenantControlPlaneSpec{
			DataStore:          "new-ds",
			DataStoreOverrides: []kamajiv1alpha1.DataStoreOverride{{Resource: "/events", DataStore: "events-ds"}},
		},
	}
	tcp.Status.Storage.DataStoreName = "new-ds"
	tcp.Status.Storage.UsedDataStores = []string{"old-ds"}

	connections := map[string]datastore.Connection{
		"events-ds": stubConnection{},
		"new-ds":    stubConnection{},
		"old-ds":    stubConnection{},
	}
	dataStores := map[string]kamajiv1alpha1.DataStore{}
	for name := range connections {
		dataStores[name] = kamajiv1alpha1.DataStore{ObjectMeta: metav1.ObjectMeta{Name: name}}
	}

	got := GetDeletableResources(tcp, GroupDeletableResourceBuilderConfiguration{
		dataStores:  dataStores,
		connections: connections,
	})

	var setups []string

	for _, resource := range got {
		switch typed := resource.(type) {
		case *ds.Setup:
			setups = append(setups, typed.DataStore.GetName())

			if !typed.SkipFinalizerRemoval {
				t.Fatalf("Setup for %q must leave the finalizer to the last deletable resource", typed.DataStore.GetName())
			}
		case *ds.Finalizer, *ds.Config:
		default:
			t.Fatalf("unexpected deletable resource %T", resource)
		}
	}

	want := []string{"events-ds", "new-ds", "old-ds"}
	if !slices.Equal(setups, want) {
		t.Fatalf("clean-up DataStores = %v, want %v", setups, want)
	}

	if _, ok := got[len(got)-1].(*ds.Finalizer); !ok {
		t.Fatalf("last deletable resource = %T, want *ds.Finalizer", got[len(got)-1])
	}
}

func TestGetDeletableResourcesNeedsTheDatastoreFinalizer(t *testing.T) {
	t.Parallel()

	tcp := &kamajiv1alpha1.TenantControlPlane{ObjectMeta: metav1.ObjectMeta{Name: "tcp", Namespace: "default"}}
	if got := GetDeletableResources(tcp, GroupDeletableResourceBuilderConfiguration{}); len(got) != 0 {
		t.Fatalf("GetDeletableResources() = %v, want no resources without the datastore finalizer", got)
	}
}

func TestGetResources_GatewayResourcesFollowFlag(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		enabled bool
	}{
		{name: "gateway api enabled", enabled: true},
		{name: "gateway api disabled", enabled: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			config := GroupResourceBuilderConfiguration{
				client:            fake.NewClientBuilder().Build(),
				Connection:        stubConnection{},
				GatewayAPIEnabled: tt.enabled,
			}

			var kubernetesGateway, konnectivityGateway bool

			for _, resource := range GetResources(context.Background(), config) {
				switch resource.(type) {
				case *resources.KubernetesGatewayResource:
					kubernetesGateway = true
				case *konnectivity.KubernetesKonnectivityGatewayResource:
					konnectivityGateway = true
				}
			}

			if kubernetesGateway != tt.enabled || konnectivityGateway != tt.enabled {
				t.Fatalf("want gateway resources present=%t, got KubernetesGatewayResource=%t KubernetesKonnectivityGatewayResource=%t", tt.enabled, kubernetesGateway, konnectivityGateway)
			}
		})
	}
}
