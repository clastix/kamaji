// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package crypto

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"

	kubeadmapi "k8s.io/kubernetes/cmd/kubeadm/app/apis/kubeadm"
)

func TestParsePrivateKeyBytes(t *testing.T) {
	tests := []struct {
		name      string
		keyType   string
		keyGen    func() []byte
		wantError bool
	}{
		{
			name:    "PKCS1 RSA key",
			keyType: "PKCS1",
			keyGen: func() []byte {
				privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
				if err != nil {
					t.Fatalf("failed to generate RSA key: %v", err)
				}
				keyBytes := x509.MarshalPKCS1PrivateKey(privateKey)

				return pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: keyBytes})
			},
			wantError: false,
		},
		{
			name:    "PKCS8 RSA key",
			keyType: "PKCS8",
			keyGen: func() []byte {
				privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
				if err != nil {
					t.Fatalf("failed to generate RSA key: %v", err)
				}
				pkcs8Bytes, err := x509.MarshalPKCS8PrivateKey(privateKey)
				if err != nil {
					t.Fatalf("failed to marshal PKCS8: %v", err)
				}

				return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8Bytes})
			},
			wantError: false,
		},
		{
			name:    "EC key",
			keyType: "EC",
			keyGen: func() []byte {
				privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
				if err != nil {
					t.Fatalf("failed to generate EC key: %v", err)
				}
				ecBytes, err := x509.MarshalECPrivateKey(privateKey)
				if err != nil {
					t.Fatalf("failed to marshal EC: %v", err)
				}

				return pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: ecBytes})
			},
			wantError: false,
		},
		{
			name:    "invalid key",
			keyType: "invalid",
			keyGen: func() []byte {
				return pem.EncodeToMemory(&pem.Block{Type: "UNKNOWN", Bytes: []byte("not a valid key")})
			},
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			keyBytes := tt.keyGen()
			_, err := ParsePrivateKeyBytes(keyBytes)
			if (err != nil) != tt.wantError {
				t.Errorf("ParsePrivateKeyBytes() error = %v, wantError %v", err, tt.wantError)
			}
		})
	}
}

func GenerateSelfSignedCA() ([]byte, []byte, error) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, nil, err
	}

	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject: pkix.Name{
			CommonName: "test-ca",
		},
		NotBefore:             time.Now(),
		NotAfter:              time.Now().Add(365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}

	certDER, err := x509.CreateCertificate(rand.Reader, template, template, &privateKey.PublicKey, privateKey)
	if err != nil {
		return nil, nil, err
	}

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(privateKey)})

	return certPEM, keyPEM, nil
}

func TestNewCertificateTemplate(t *testing.T) {
	a := NewCertificateTemplate("a")
	b := NewCertificateTemplate("b")

	if len(a.ExtKeyUsage) != 1 || a.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth {
		t.Errorf("expected only the client auth extended key usage, got %v", a.ExtKeyUsage)
	}

	if a.SerialNumber.Cmp(b.SerialNumber) == 0 {
		t.Errorf("expected distinct serial numbers, got %v twice", a.SerialNumber)
	}

	if len(a.SubjectKeyId) != 0 {
		t.Errorf("expected no static SubjectKeyId, got %v", a.SubjectKeyId)
	}
}

func TestValidateKeyAlgorithm(t *testing.T) {
	for _, alg := range []kubeadmapi.EncryptionAlgorithmType{
		kubeadmapi.EncryptionAlgorithmRSA2048,
		kubeadmapi.EncryptionAlgorithmRSA3072,
		kubeadmapi.EncryptionAlgorithmRSA4096,
	} {
		if err := ValidateKeyAlgorithm(alg); err != nil {
			t.Errorf("ValidateKeyAlgorithm(%q) = %v, want nil", alg, err)
		}
	}

	for _, alg := range []kubeadmapi.EncryptionAlgorithmType{
		"",
		kubeadmapi.EncryptionAlgorithmECDSAP256,
		kubeadmapi.EncryptionAlgorithmECDSAP384,
		"RSA-1024",
		"rsa-3072",
	} {
		if err := ValidateKeyAlgorithm(alg); err == nil {
			t.Errorf("ValidateKeyAlgorithm(%q) = nil, want an error", alg)
		}
	}
}

func TestGenerateCertificatePrivateKeyPairKeySize(t *testing.T) {
	caCert, caKey, err := GenerateSelfSignedCA()
	if err != nil {
		t.Fatalf("failed to generate CA: %v", err)
	}

	tests := []struct {
		algorithm kubeadmapi.EncryptionAlgorithmType
		wantBits  int
	}{
		{"", 2048}, // kubeadm's meaning of an unset algorithm
		{kubeadmapi.EncryptionAlgorithmRSA2048, 2048},
		{kubeadmapi.EncryptionAlgorithmRSA3072, 3072},
		{kubeadmapi.EncryptionAlgorithmRSA4096, 4096},
	}
	for _, tt := range tests {
		t.Run(string(tt.algorithm), func(t *testing.T) {
			crt, key, err := GenerateCertificatePrivateKeyPair(NewCertificateTemplate("test"), caCert, caKey, tt.algorithm)
			if err != nil {
				t.Fatalf("GenerateCertificatePrivateKeyPair() error = %v", err)
			}

			block, _ := pem.Decode(key.Bytes())
			if block == nil || block.Type != "RSA PRIVATE KEY" {
				t.Fatalf("expected a PKCS#1 RSA PEM block, got %+v", block)
			}
			privateKey, err := x509.ParsePKCS1PrivateKey(block.Bytes)
			if err != nil {
				t.Fatalf("failed to parse private key: %v", err)
			}
			if got := privateKey.N.BitLen(); got != tt.wantBits {
				t.Errorf("expected a %d-bit key, got %d bits", tt.wantBits, got)
			}

			if valid, err := IsValidCertificateKeyPairBytes(crt.Bytes(), key.Bytes(), time.Hour); err != nil || !valid {
				t.Errorf("expected a valid certificate and key pair, got valid=%v err=%v", valid, err)
			}
		})
	}
}

func TestGenerateCertificatePrivateKeyPairRefusesECDSA(t *testing.T) {
	caCert, caKey, err := GenerateSelfSignedCA()
	if err != nil {
		t.Fatalf("failed to generate CA: %v", err)
	}

	if _, _, err = GenerateCertificatePrivateKeyPair(NewCertificateTemplate("test"), caCert, caKey, kubeadmapi.EncryptionAlgorithmECDSAP384); err == nil {
		t.Fatal("expected an error for ECDSA-P384, got none")
	}
}
