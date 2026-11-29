// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package datastore

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
	"github.com/clastix/kamaji/internal/crypto"
)

func testCA(t *testing.T) (certPEM, keyPEM []byte) {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}

	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}

	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}

	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})

	return certPEM, keyPEM
}

func TestCertificateWritesEtcdServerPair(t *testing.T) {
	caCert, caKey := testCA(t)

	clientCert := &kamajiv1alpha1.ClientCertificate{
		Certificate: kamajiv1alpha1.ContentRef{Content: []byte("client-crt")},
		PrivateKey:  kamajiv1alpha1.ContentRef{Content: []byte("client-key")},
	}

	tests := []struct {
		name          string
		driver        kamajiv1alpha1.Driver
		clientCert    *kamajiv1alpha1.ClientCertificate
		wantGenerated bool
		wantCopied    bool
	}{
		{name: "etcd with a client certificate", driver: kamajiv1alpha1.EtcdDriver, clientCert: clientCert, wantGenerated: true},
		{name: "etcd without a client certificate", driver: kamajiv1alpha1.EtcdDriver, wantGenerated: true},
		{name: "SQL driver with a client certificate", driver: kamajiv1alpha1.KinePostgreSQLDriver, clientCert: clientCert, wantCopied: true},
		{name: "SQL driver without a client certificate", driver: kamajiv1alpha1.KinePostgreSQLDriver},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scheme := runtime.NewScheme()
			if err := kamajiv1alpha1.AddToScheme(scheme); err != nil {
				t.Fatal(err)
			}
			if err := corev1.AddToScheme(scheme); err != nil {
				t.Fatal(err)
			}

			tcp := &kamajiv1alpha1.TenantControlPlane{
				ObjectMeta: metav1.ObjectMeta{Name: "tcp", Namespace: "default", UID: "uid"},
			}
			tcp.Status.Storage.Setup.User = "tcp-user"

			r := &Certificate{
				Client: fake.NewClientBuilder().WithScheme(scheme).Build(),
				DataStore: kamajiv1alpha1.DataStore{
					Spec: kamajiv1alpha1.DataStoreSpec{
						Driver: tt.driver,
						TLSConfig: &kamajiv1alpha1.TLSConfig{
							CertificateAuthority: kamajiv1alpha1.CertKeyPair{
								Certificate: kamajiv1alpha1.ContentRef{Content: caCert},
								PrivateKey:  &kamajiv1alpha1.ContentRef{Content: caKey},
							},
							ClientCertificate: tt.clientCert,
						},
					},
				},
				CertExpirationThreshold: time.Hour,
			}

			ctx := context.Background()
			if err := r.Define(ctx, tcp); err != nil {
				t.Fatal(err)
			}
			if err := r.mutate(ctx, tcp)(); err != nil {
				t.Fatal(err)
			}

			crt, key := r.resource.Data["server.crt"], r.resource.Data["server.key"]

			switch {
			case tt.wantGenerated:
				if valid, err := crypto.IsValidCertificateKeyPairBytes(crt, key, time.Hour); err != nil || !valid {
					t.Errorf("server.crt/server.key not a valid generated pair: valid=%v err=%v", valid, err)
				}
			case tt.wantCopied:
				if string(crt) != "client-crt" || string(key) != "client-key" {
					t.Errorf("client certificate not copied: crt=%q key=%q", crt, key)
				}
			default:
				if crt != nil || key != nil {
					t.Errorf("unexpected server.crt/server.key: crt=%q key=%q", crt, key)
				}
			}
		})
	}
}
