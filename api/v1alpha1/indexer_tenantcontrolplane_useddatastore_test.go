// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"slices"
	"testing"
)

func TestTenantControlPlaneReferencedDataStores(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		tcp  TenantControlPlane
		want []string
	}{
		{
			name: "empty references",
			tcp:  TenantControlPlane{},
			want: []string{},
		},
		{
			name: "status, spec, and deduplicated overrides",
			tcp: TenantControlPlane{
				Spec: TenantControlPlaneSpec{
					DataStore: "primary-new",
					DataStoreOverrides: []DataStoreOverride{
						{Resource: "/events", DataStore: "events-ds"},
						{Resource: "/leases", DataStore: "events-ds"},
						{Resource: "/secrets", DataStore: "primary-old"},
					},
				},
				Status: TenantControlPlaneStatus{
					Storage: StorageStatus{
						DataStoreName: "primary-old",
					},
				},
			},
			want: []string{"events-ds", "primary-new", "primary-old"},
		},
	}

	indexer := &TenantControlPlaneStatusDataStore{}
	extract := indexer.ExtractValue()

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := extract(&tt.tcp)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("ExtractValue() = %v, want %v", got, tt.want)
			}
		})
	}
}
