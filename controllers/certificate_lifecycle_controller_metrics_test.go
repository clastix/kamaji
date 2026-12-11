// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package controllers

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8stypes "k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
	"github.com/clastix/kamaji/internal/constants"
	"github.com/clastix/kamaji/internal/metrics"
	"github.com/clastix/kamaji/internal/utilities"
)

const testTenantControlPlaneName = "tcp-a"

func TestCertificateLifecycleRecordsCertificatesInStore(t *testing.T) {
	t.Parallel()

	validCertPEM := mustCertificatePEM(t, time.Now().Add(48*time.Hour))
	expiringCertPEM := mustCertificatePEM(t, time.Now().Add(30*time.Minute))

	paused := certificateSecret("cert-paused", utilities.CertificateX509Label, validCertPEM)
	paused.Annotations = map[string]string{kamajiv1alpha1.PausedReconciliationAnnotation: "true"}

	cl := fake.NewClientBuilder().WithScheme(certificateTestScheme(t)).WithObjects(
		certificateSecret("cert-valid", utilities.CertificateX509Label, validCertPEM),
		certificateSecret("cert-expiring", utilities.CertificateX509Label, expiringCertPEM),
		certificateSecret("cert-invalid", utilities.CertificateX509Label, []byte("not-a-certificate")),
		paused,
	).Build()

	store := metrics.NewCertificateStore()
	s := newTestCertificateLifecycle(cl, store)

	for _, name := range []string{"cert-valid", "cert-expiring", "cert-invalid", "cert-paused"} {
		if _, err := s.Reconcile(t.Context(), certificateRequest(name)); err != nil {
			t.Fatalf("reconcile %s returned error: %v", name, err)
		}
	}

	counts := store.Counts(time.Now().Add(s.Deadline))[k8stypes.NamespacedName{Namespace: metav1.NamespaceDefault, Name: testTenantControlPlaneName}]
	assertCertificateCount(t, counts, metrics.CertificateStatusValid, metrics.CertificateStrategyX509, 2)
	assertCertificateCount(t, counts, metrics.CertificateStatusExpiring, metrics.CertificateStrategyX509, 1)
	assertCertificateCount(t, counts, metrics.CertificateStatusInvalid, metrics.CertificateStrategyX509, 1)
}

func TestCertificateLifecycleForgetsDeletedSecrets(t *testing.T) {
	t.Parallel()

	secret := certificateSecret("cert-valid", utilities.CertificateX509Label, mustCertificatePEM(t, time.Now().Add(48*time.Hour)))
	cl := fake.NewClientBuilder().WithScheme(certificateTestScheme(t)).WithObjects(secret).Build()

	store := metrics.NewCertificateStore()
	s := newTestCertificateLifecycle(cl, store)

	if _, err := s.Reconcile(t.Context(), certificateRequest("cert-valid")); err != nil {
		t.Fatalf("reconcile returned error: %v", err)
	}
	if store.Len() != 1 {
		t.Fatalf("expected the Secret to be stored, got %d entries", store.Len())
	}

	if err := cl.Delete(t.Context(), secret); err != nil {
		t.Fatalf("failed deleting Secret: %v", err)
	}

	if _, err := s.Reconcile(t.Context(), certificateRequest("cert-valid")); err != nil {
		t.Fatalf("reconcile returned error: %v", err)
	}
	if store.Len() != 0 {
		t.Fatalf("expected the deleted Secret to be forgotten, got %d entries", store.Len())
	}
}

func TestCertificateLifecycleForgetsSecretsLosingTheirLabels(t *testing.T) {
	t.Parallel()

	secret := certificateSecret("cert-valid", utilities.CertificateX509Label, mustCertificatePEM(t, time.Now().Add(48*time.Hour)))
	cl := fake.NewClientBuilder().WithScheme(certificateTestScheme(t)).WithObjects(secret).Build()

	store := metrics.NewCertificateStore()
	s := newTestCertificateLifecycle(cl, store)

	if _, err := s.Reconcile(t.Context(), certificateRequest("cert-valid")); err != nil {
		t.Fatalf("reconcile returned error: %v", err)
	}

	delete(secret.Labels, constants.ControllerLabelResource)

	if err := cl.Update(t.Context(), secret); err != nil {
		t.Fatalf("failed updating Secret: %v", err)
	}

	if _, err := s.Reconcile(t.Context(), certificateRequest("cert-valid")); err != nil {
		t.Fatalf("reconcile returned error: %v", err)
	}
	if store.Len() != 0 {
		t.Fatalf("expected the unlabelled Secret to be forgotten, got %d entries", store.Len())
	}
}

func TestCertificateSecretPredicateAcceptsLabelRemoval(t *testing.T) {
	t.Parallel()

	labelled := certificateSecret("cert", utilities.CertificateKubeconfigLabel, nil)
	unlabelled := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "cert", Namespace: metav1.NamespaceDefault}}

	p := certificateSecretPredicate()

	if !p.Update(event.UpdateEvent{ObjectOld: labelled, ObjectNew: unlabelled}) {
		t.Fatal("expected the update removing the label to be accepted")
	}
	if p.Update(event.UpdateEvent{ObjectOld: unlabelled, ObjectNew: unlabelled}) {
		t.Fatal("expected updates of unrelated Secrets to be filtered out")
	}
	if p.Create(event.CreateEvent{Object: unlabelled}) {
		t.Fatal("expected unrelated Secrets to be filtered out on creation")
	}
	if !p.Create(event.CreateEvent{Object: labelled}) {
		t.Fatal("expected certificate Secrets to be accepted on creation")
	}
}

func BenchmarkCertificateLifecycleReconcile(b *testing.B) {
	const secretsPerTenantControlPlane = 9

	certPEM := mustCertificatePEM(b, time.Now().Add(48*time.Hour))

	for _, tenants := range []int{10, 100, 1000} {
		b.Run(fmt.Sprintf("tenants=%d", tenants), func(b *testing.B) {
			objects := make([]client.Object, 0, tenants*secretsPerTenantControlPlane)
			for i := range tenants * secretsPerTenantControlPlane {
				objects = append(objects, certificateSecret(fmt.Sprintf("cert-%d", i), utilities.CertificateX509Label, certPEM))
			}

			cl := fake.NewClientBuilder().WithScheme(certificateTestScheme(b)).WithObjects(objects...).Build()
			s := newTestCertificateLifecycle(cl, metrics.NewCertificateStore())
			request := certificateRequest("cert-0")

			b.ReportAllocs()
			b.ResetTimer()

			for range b.N {
				if _, err := s.Reconcile(b.Context(), request); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func newTestCertificateLifecycle(cl client.Client, store *metrics.CertificateStore) *CertificateLifecycle {
	return &CertificateLifecycle{
		Deadline:         24 * time.Hour,
		ReconcileTimeout: time.Minute,
		EnqueueFn:        func(*corev1.Secret) {},
		Store:            store,
		client:           cl,
	}
}

func certificateTestScheme(tb testing.TB) *runtime.Scheme {
	tb.Helper()

	scheme := runtime.NewScheme()
	if err := kamajiv1alpha1.AddToScheme(scheme); err != nil {
		tb.Fatalf("failed adding kamaji scheme: %v", err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		tb.Fatalf("failed adding corev1 scheme: %v", err)
	}

	return scheme
}

func certificateSecret(name, strategy string, certPEM []byte) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: metav1.NamespaceDefault,
			Labels: map[string]string{
				constants.ControlPlaneLabelKey:    testTenantControlPlaneName,
				constants.ControllerLabelResource: strategy,
			},
		},
		Data: map[string][]byte{corev1.TLSCertKey: certPEM},
	}
}

func certificateRequest(name string) reconcile.Request {
	return reconcile.Request{NamespacedName: k8stypes.NamespacedName{Namespace: metav1.NamespaceDefault, Name: name}}
}

func assertCertificateCount(t *testing.T, counts map[string]map[string]int, status, strategy string, want int) {
	t.Helper()

	if got := counts[status][strategy]; got != want {
		t.Fatalf("expected %s/%s to be %d, got %d", status, strategy, want, got)
	}
}

func mustCertificatePEM(tb testing.TB, notAfter time.Time) []byte {
	tb.Helper()

	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		tb.Fatalf("failed generating key: %v", err)
	}

	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "metrics-test"},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
	}

	derBytes, err := x509.CreateCertificate(rand.Reader, template, template, &privateKey.PublicKey, privateKey)
	if err != nil {
		tb.Fatalf("failed creating certificate: %v", err)
	}

	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: derBytes})
}
