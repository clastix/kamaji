// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"sync"
	"time"

	k8stypes "k8s.io/apimachinery/pkg/types"
)

// CertificateStore keeps the last observed state of each certificate Secret, so scrapes never parse certificates.
type CertificateStore struct {
	mu      sync.RWMutex
	entries map[k8stypes.NamespacedName]certificateEntry
}

type certificateEntry struct {
	tenantControlPlane k8stypes.NamespacedName
	strategy           string
	notAfter           time.Time
	invalid            bool
}

// UpsertCertificateParams describes the observed state of a certificate Secret.
type UpsertCertificateParams struct {
	Secret             k8stypes.NamespacedName
	TenantControlPlane string
	Strategy           string
	NotAfter           time.Time
	Invalid            bool
}

func NewCertificateStore() *CertificateStore {
	return &CertificateStore{entries: map[k8stypes.NamespacedName]certificateEntry{}}
}

func (s *CertificateStore) Upsert(params UpsertCertificateParams) {
	if s == nil {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.entries[params.Secret] = certificateEntry{
		tenantControlPlane: k8stypes.NamespacedName{Namespace: params.Secret.Namespace, Name: params.TenantControlPlane},
		strategy:           params.Strategy,
		notAfter:           params.NotAfter,
		invalid:            params.Invalid,
	}
}

func (s *CertificateStore) Delete(secret k8stypes.NamespacedName) {
	if s == nil {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.entries, secret)
}

func (s *CertificateStore) Len() int {
	if s == nil {
		return 0
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	return len(s.entries)
}

// Counts aggregates the stored certificates per TenantControlPlane, status and strategy.
func (s *CertificateStore) Counts(deadline time.Time) map[k8stypes.NamespacedName]map[string]map[string]int {
	counts := map[k8stypes.NamespacedName]map[string]map[string]int{}

	if s == nil {
		return counts
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, entry := range s.entries {
		tcpCounts, ok := counts[entry.tenantControlPlane]
		if !ok {
			tcpCounts = NewCertificateStatusCounts()
			counts[entry.tenantControlPlane] = tcpCounts
		}

		tcpCounts[entry.status(deadline)][entry.strategy]++
	}

	return counts
}

func (e certificateEntry) status(deadline time.Time) string {
	if e.invalid {
		return CertificateStatusInvalid
	}

	if deadline.After(e.notAfter) {
		return CertificateStatusExpiring
	}

	return CertificateStatusValid
}
