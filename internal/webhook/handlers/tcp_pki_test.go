// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package handlers

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
)

func pkiTestCertificate(t *testing.T) (certPEM, keyPEM []byte) {
	t.Helper()

	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	template := x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test-ca"},
		NotBefore:             time.Now(),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}

	certDER, err := x509.CreateCertificate(rand.Reader, &template, &template, &privateKey.PublicKey, privateKey)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}

	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER}),
		pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(privateKey)})
}

func TestTenantControlPlanePKIValidate(t *testing.T) {
	t.Parallel()

	certPEM, keyPEM := pkiTestCertificate(t)
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "tenant-ca", Namespace: "default"},
		Type:       corev1.SecretTypeTLS,
		Data: map[string][]byte{
			corev1.TLSCertKey:       certPEM,
			corev1.TLSPrivateKeyKey: keyPEM,
		},
	}

	tcp := &kamajiv1alpha1.TenantControlPlane{
		ObjectMeta: metav1.ObjectMeta{Name: "tcp", Namespace: "default"},
		Spec: kamajiv1alpha1.TenantControlPlaneSpec{
			Security: kamajiv1alpha1.SecuritySpec{
				PKI: kamajiv1alpha1.PKISpec{
					CA: &kamajiv1alpha1.PKICertificate{
						SecretRef: corev1.LocalObjectReference{Name: secret.Name},
					},
				},
			},
		},
	}

	handler := TenantControlPlanePKI{
		Client: fake.NewClientBuilder().WithObjects(secret).Build(),
	}

	t.Run("accepts a valid provided CA", func(t *testing.T) {
		t.Parallel()
		if err := handler.ValidatePKI(context.Background(), tcp.DeepCopy()); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("rejects a missing Secret", func(t *testing.T) {
		t.Parallel()
		invalid := tcp.DeepCopy()
		invalid.Spec.Security.PKI.CA.SecretRef.Name = "missing"
		err := handler.ValidatePKI(context.Background(), invalid)
		if err == nil || !strings.Contains(err.Error(), "not found") {
			t.Fatalf("expected not found error, got %v", err)
		}
	})

	t.Run("rejects a Secret without tls.key", func(t *testing.T) {
		t.Parallel()
		broken := secret.DeepCopy()
		delete(broken.Data, corev1.TLSPrivateKeyKey)
		h := TenantControlPlanePKI{Client: fake.NewClientBuilder().WithObjects(broken).Build()}
		err := h.ValidatePKI(context.Background(), tcp.DeepCopy())
		if err == nil || !strings.Contains(err.Error(), corev1.TLSPrivateKeyKey) {
			t.Fatalf("expected tls.key error, got %v", err)
		}
	})

	t.Run("accepts a service account key Secret with only tls.key", func(t *testing.T) {
		t.Parallel()
		_, saKeyPEM := pkiTestCertificate(t)
		saSecret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "sa-key", Namespace: "default"},
			Type:       corev1.SecretTypeOpaque,
			Data: map[string][]byte{
				corev1.TLSPrivateKeyKey: saKeyPEM,
			},
		}
		saTCP := tcp.DeepCopy()
		saTCP.Spec.Security.PKI = kamajiv1alpha1.PKISpec{
			ServiceAccount: &kamajiv1alpha1.PKICertificate{
				SecretRef: corev1.LocalObjectReference{Name: saSecret.Name},
			},
		}
		h := TenantControlPlanePKI{Client: fake.NewClientBuilder().WithObjects(saSecret).Build()}
		if err := h.ValidatePKI(context.Background(), saTCP); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("skips validation when no PKI entries are set", func(t *testing.T) {
		t.Parallel()
		empty := tcp.DeepCopy()
		empty.Spec.Security.PKI = kamajiv1alpha1.PKISpec{}
		if err := handler.ValidatePKI(context.Background(), empty); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}
