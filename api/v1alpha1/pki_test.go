// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
)

func TestPKISpecHelpers(t *testing.T) {
	t.Parallel()

	t.Run("empty", func(t *testing.T) {
		t.Parallel()
		var pki PKISpec
		if pki.HasProvidedCertificates() {
			t.Fatal("expected empty PKISpec to report no provided certificates")
		}
		if names := pki.SecretNames(); len(names) != 0 {
			t.Fatalf("expected no secret names, got %v", names)
		}
	})

	t.Run("all entries", func(t *testing.T) {
		t.Parallel()
		pki := PKISpec{
			CA:               &PKICertificate{SecretRef: corev1.LocalObjectReference{Name: "ca-cert"}},
			APIServer:        &PKICertificate{SecretRef: corev1.LocalObjectReference{Name: "api-server-cert"}},
			KubeletClient:    &PKICertificate{SecretRef: corev1.LocalObjectReference{Name: "kubelet-client-cert"}},
			FrontProxyCA:     &PKICertificate{SecretRef: corev1.LocalObjectReference{Name: "front-proxy-ca-cert"}},
			FrontProxyClient: &PKICertificate{SecretRef: corev1.LocalObjectReference{Name: "front-proxy-client-cert"}},
			ServiceAccount:   &PKICertificate{SecretRef: corev1.LocalObjectReference{Name: "sa-keys"}},
		}
		if !pki.HasProvidedCertificates() {
			t.Fatal("expected provided certificates")
		}
		if got, want := len(pki.SecretNames()), 6; got != want {
			t.Fatalf("SecretNames() len = %d, want %d (%v)", got, want, pki.SecretNames())
		}
	})

	t.Run("deduplicate secret names", func(t *testing.T) {
		t.Parallel()
		pki := PKISpec{
			CA:        &PKICertificate{SecretRef: corev1.LocalObjectReference{Name: "shared"}},
			APIServer: &PKICertificate{SecretRef: corev1.LocalObjectReference{Name: "shared"}},
		}
		names := pki.SecretNames()
		if len(names) != 1 || names[0] != "shared" {
			t.Fatalf("SecretNames() = %v, want [shared]", names)
		}
	})

	t.Run("deepcopy", func(t *testing.T) {
		t.Parallel()
		tcp := &TenantControlPlane{}
		tcp.Spec.Security.PKI = PKISpec{
			CA: &PKICertificate{SecretRef: corev1.LocalObjectReference{Name: "ca-cert"}},
		}
		copied := tcp.DeepCopy()
		copied.Spec.Security.PKI.CA.SecretRef.Name = "changed"
		if tcp.Spec.Security.PKI.CA.SecretRef.Name != "ca-cert" {
			t.Fatal("deepcopy mutated the original PKI certificate reference")
		}
	})
}
