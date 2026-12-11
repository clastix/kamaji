// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"testing"
	"time"

	k8stypes "k8s.io/apimachinery/pkg/types"
)

func TestCertificateStoreCounts(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.December, 8, 12, 0, 0, 0, time.UTC)
	deadline := now.Add(24 * time.Hour)

	store := NewCertificateStore()
	store.Upsert(UpsertCertificateParams{Secret: secretName("valid"), TenantControlPlane: "tcp-a", Strategy: CertificateStrategyX509, NotAfter: now.Add(48 * time.Hour)})
	store.Upsert(UpsertCertificateParams{Secret: secretName("expiring"), TenantControlPlane: "tcp-a", Strategy: CertificateStrategyX509, NotAfter: now.Add(time.Hour)})
	store.Upsert(UpsertCertificateParams{Secret: secretName("invalid"), TenantControlPlane: "tcp-a", Strategy: CertificateStrategyKubeconfig, Invalid: true})
	store.Upsert(UpsertCertificateParams{Secret: secretName("other"), TenantControlPlane: "tcp-b", Strategy: CertificateStrategyKubeconfig, NotAfter: now.Add(48 * time.Hour)})

	counts := store.Counts(deadline)

	tcpA := counts[k8stypes.NamespacedName{Namespace: "default", Name: "tcp-a"}]
	assertCount(t, tcpA, CertificateStatusValid, CertificateStrategyX509, 1)
	assertCount(t, tcpA, CertificateStatusExpiring, CertificateStrategyX509, 1)
	assertCount(t, tcpA, CertificateStatusInvalid, CertificateStrategyKubeconfig, 1)
	assertCount(t, tcpA, CertificateStatusValid, CertificateStrategyKubeconfig, 0)

	tcpB := counts[k8stypes.NamespacedName{Namespace: "default", Name: "tcp-b"}]
	assertCount(t, tcpB, CertificateStatusValid, CertificateStrategyKubeconfig, 1)
}

func TestCertificateStoreExpiringIsEvaluatedAtReadTime(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.December, 8, 12, 0, 0, 0, time.UTC)

	store := NewCertificateStore()
	store.Upsert(UpsertCertificateParams{Secret: secretName("crt"), TenantControlPlane: "tcp-a", Strategy: CertificateStrategyX509, NotAfter: now.Add(36 * time.Hour)})

	key := k8stypes.NamespacedName{Namespace: "default", Name: "tcp-a"}

	assertCount(t, store.Counts(now.Add(24 * time.Hour))[key], CertificateStatusValid, CertificateStrategyX509, 1)
	assertCount(t, store.Counts(now.Add(48 * time.Hour))[key], CertificateStatusExpiring, CertificateStrategyX509, 1)
}

func TestCertificateStoreUpsertReplacesAndDeleteForgets(t *testing.T) {
	t.Parallel()

	now := time.Now()

	store := NewCertificateStore()
	store.Upsert(UpsertCertificateParams{Secret: secretName("crt"), TenantControlPlane: "tcp-a", Strategy: CertificateStrategyX509, NotAfter: now.Add(48 * time.Hour)})
	// The Secret moved to another TenantControlPlane and became invalid.
	store.Upsert(UpsertCertificateParams{Secret: secretName("crt"), TenantControlPlane: "tcp-b", Strategy: CertificateStrategyX509, Invalid: true})

	if store.Len() != 1 {
		t.Fatalf("expected a single entry after the replacement, got %d", store.Len())
	}

	counts := store.Counts(now)
	if _, ok := counts[k8stypes.NamespacedName{Namespace: "default", Name: "tcp-a"}]; ok {
		t.Fatal("expected tcp-a to have no certificates after the replacement")
	}
	assertCount(t, counts[k8stypes.NamespacedName{Namespace: "default", Name: "tcp-b"}], CertificateStatusInvalid, CertificateStrategyX509, 1)

	store.Delete(secretName("crt"))

	if store.Len() != 0 || len(store.Counts(now)) != 0 {
		t.Fatalf("expected an empty store after the deletion, got %d entries", store.Len())
	}
}

func TestCertificateStoreNilIsSafe(t *testing.T) {
	t.Parallel()

	var store *CertificateStore

	store.Upsert(UpsertCertificateParams{Secret: secretName("crt")})
	store.Delete(secretName("crt"))

	if store.Len() != 0 || len(store.Counts(time.Now())) != 0 {
		t.Fatal("expected a nil store to report nothing")
	}
}

func secretName(name string) k8stypes.NamespacedName {
	return k8stypes.NamespacedName{Namespace: "default", Name: name}
}

func assertCount(t *testing.T, counts map[string]map[string]int, status, strategy string, want int) {
	t.Helper()

	if got := counts[status][strategy]; got != want {
		t.Fatalf("expected %s/%s to be %d, got %d", status, strategy, want, got)
	}
}
