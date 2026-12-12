// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package e2e

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	kubeadmconstants "k8s.io/kubernetes/cmd/kubeadm/app/constants"
	pointer "k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
)

func uniqueName(prefix string) string {
	// Keep names short: TCP-derived Secret names must stay within the 63-char DNS label limit.
	return fmt.Sprintf("%s-%x", prefix, time.Now().UnixNano()&0xffffffff)
}

type testCertificatePair struct {
	certPEM []byte
	keyPEM  []byte
	key     *rsa.PrivateKey
	cert    *x509.Certificate
}

func mustGenerateCA(commonName string) testCertificatePair {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	Expect(err).ToNot(HaveOccurred())

	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject: pkix.Name{
			Organization: []string{"Kamaji E2E"},
			CommonName:   commonName,
		},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}

	certDER, err := x509.CreateCertificate(rand.Reader, template, template, &privateKey.PublicKey, privateKey)
	Expect(err).ToNot(HaveOccurred())

	cert, err := x509.ParseCertificate(certDER)
	Expect(err).ToNot(HaveOccurred())

	return testCertificatePair{
		certPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER}),
		keyPEM:  pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(privateKey)}),
		key:     privateKey,
		cert:    cert,
	}
}

func mustGenerateLeaf(parent testCertificatePair, commonName string, usages []x509.ExtKeyUsage, dnsNames []string, ips []net.IP) testCertificatePair {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	Expect(err).ToNot(HaveOccurred())

	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	Expect(err).ToNot(HaveOccurred())

	template := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			Organization: []string{"Kamaji E2E"},
			CommonName:   commonName,
		},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           usages,
		BasicConstraintsValid: true,
		DNSNames:              dnsNames,
		IPAddresses:           ips,
	}

	certDER, err := x509.CreateCertificate(rand.Reader, template, parent.cert, &privateKey.PublicKey, parent.key)
	Expect(err).ToNot(HaveOccurred())

	cert, err := x509.ParseCertificate(certDER)
	Expect(err).ToNot(HaveOccurred())

	return testCertificatePair{
		certPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER}),
		keyPEM:  pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(privateKey)}),
		key:     privateKey,
		cert:    cert,
	}
}

func mustGenerateServiceAccountKey() []byte {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	Expect(err).ToNot(HaveOccurred())

	return pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(privateKey)})
}

func newTLSSecret(name string, pair testCertificatePair) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: "default",
		},
		Type: corev1.SecretTypeTLS,
		Data: map[string][]byte{
			corev1.TLSCertKey:       pair.certPEM,
			corev1.TLSPrivateKeyKey: pair.keyPEM,
		},
	}
}

func newServiceAccountSecret(name string, keyPEM []byte) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: "default",
		},
		Type: corev1.SecretTypeOpaque,
		Data: map[string][]byte{
			corev1.TLSPrivateKeyKey: keyPEM,
		},
	}
}

func baseProvidedTCP(name string) *kamajiv1alpha1.TenantControlPlane {
	return &kamajiv1alpha1.TenantControlPlane{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: "default",
		},
		Spec: kamajiv1alpha1.TenantControlPlaneSpec{
			ControlPlane: kamajiv1alpha1.ControlPlane{
				Deployment: kamajiv1alpha1.DeploymentSpec{
					Replicas: pointer.To(int32(1)),
				},
				Service: kamajiv1alpha1.ServiceSpec{
					ServiceType: "ClusterIP",
				},
			},
			NetworkProfile: kamajiv1alpha1.NetworkProfileSpec{
				Address: "172.18.0.3",
			},
			Kubernetes: kamajiv1alpha1.KubernetesSpec{
				Version: kamajiv1alpha1.DefaultKubernetesVersion,
				Kubelet: kamajiv1alpha1.KubeletSpec{
					ConfigurationJSONPatches: kamajiv1alpha1.JSONPatches{
						{Op: "replace", Path: "/cgroupDriver", Value: &apiextensionsv1.JSON{Raw: []byte(`"cgroupfs"`)}},
					},
				},
			},
			DataStore: "default",
		},
	}
}

func createSecret(secret *corev1.Secret) {
	Expect(k8sClient.Create(context.Background(), secret)).To(Succeed())
	DeferCleanup(func() {
		_ = k8sClient.Delete(context.Background(), secret)
	})
}

func createTCP(tcp *kamajiv1alpha1.TenantControlPlane) {
	Expect(k8sClient.Create(context.Background(), tcp)).To(Succeed())
	DeferCleanup(func() {
		_ = k8sClient.Delete(context.Background(), tcp)
	})
}

// generateTestCertificate keeps a simple CA helper for admission-only cases.
func generateTestCertificate() (certPEM, keyPEM []byte) {
	pair := mustGenerateCA("Test CA")

	return pair.certPEM, pair.keyPEM
}

var _ = Describe("Deploy TenantControlPlane with provided PKI certificates", func() {
	Context("using a provided CA certificate", func() {
		var (
			tcp      *kamajiv1alpha1.TenantControlPlane
			caSecret *corev1.Secret
		)

		BeforeEach(func() {
			caCertData, caKeyData := generateTestCertificate()
			caSecretName := uniqueName("pregen-ca-cert")

			caSecret = &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      caSecretName,
					Namespace: "default",
				},
				Type: corev1.SecretTypeTLS,
				Data: map[string][]byte{
					corev1.TLSCertKey:       caCertData,
					corev1.TLSPrivateKeyKey: caKeyData,
				},
			}

			tcp = baseProvidedTCP(uniqueName("tcp-pregenerated"))
			tcp.Spec.Security.PKI = kamajiv1alpha1.PKISpec{
				CA: &kamajiv1alpha1.PKICertificate{
					SecretRef: corev1.LocalObjectReference{Name: caSecretName},
				},
			}
		})

		JustBeforeEach(func() {
			createSecret(caSecret)
		})

		It("should deploy successfully with a provided CA certificate", func() {
			createTCP(tcp)

			Eventually(func() string {
				namespacedName := types.NamespacedName{Name: tcp.Name, Namespace: tcp.Namespace}
				_ = k8sClient.Get(context.Background(), namespacedName, tcp)
				if tcp.Status.Certificates.CA.SecretName != "" {
					return tcp.Status.Certificates.CA.SecretName
				}

				return ""
			}, "2m", "5s").Should(Equal(tcp.Name + "-ca"))

			Expect(tcp.Status.Certificates.CA.Checksum).NotTo(BeEmpty())
			Expect(tcp.Status.Certificates.CA.LastUpdate).NotTo(BeZero())

			createdSecret := &corev1.Secret{}
			Expect(k8sClient.Get(context.Background(), types.NamespacedName{
				Name:      tcp.Status.Certificates.CA.SecretName,
				Namespace: tcp.Namespace,
			}, createdSecret)).To(Succeed())

			Expect(createdSecret.Data).To(HaveKey(corev1.TLSCertKey))
			Expect(createdSecret.Data[corev1.TLSCertKey]).To(Equal(caSecret.Data[corev1.TLSCertKey]))

			StatusMustEqualTo(tcp, kamajiv1alpha1.VersionReady)
			ReadyConditionMustEqualTo(tcp, metav1.ConditionTrue, string(kamajiv1alpha1.VersionReady))
		})

		It("should stay Ready when the provided CA Secret is touched without material change", func() {
			createTCP(tcp)

			StatusMustEqualTo(tcp, kamajiv1alpha1.VersionReady)
			ReadyConditionMustEqualTo(tcp, metav1.ConditionTrue, string(kamajiv1alpha1.VersionReady))

			Expect(k8sClient.Get(context.Background(), client.ObjectKeyFromObject(tcp), tcp)).To(Succeed())
			caLastUpdate := tcp.Status.Certificates.CA.LastUpdate.DeepCopy()
			Expect(caLastUpdate).NotTo(BeNil())
			Expect(caLastUpdate.IsZero()).To(BeFalse())

			Expect(k8sClient.Get(context.Background(), client.ObjectKeyFromObject(caSecret), caSecret)).To(Succeed())
			if caSecret.Annotations == nil {
				caSecret.Annotations = map[string]string{}
			}
			caSecret.Annotations["e2e.kamaji.clastix.io/touch"] = time.Now().UTC().Format(time.RFC3339Nano)
			Expect(k8sClient.Update(context.Background(), caSecret)).To(Succeed())

			Consistently(func(g Gomega) {
				g.Expect(k8sClient.Get(context.Background(), client.ObjectKeyFromObject(tcp), tcp)).To(Succeed())
				g.Expect(tcp.Status.Kubernetes.Version.Status).NotTo(BeNil())
				g.Expect(*tcp.Status.Kubernetes.Version.Status).To(Equal(kamajiv1alpha1.VersionReady))
				g.Expect(tcp.Status.Certificates.CA.LastUpdate.Equal(caLastUpdate)).To(BeTrue())
			}, "30s", "2s").Should(Succeed())
		})

		It("should reject creation when the provided secret doesn't exist", func() {
			tcpWithBadSecret := baseProvidedTCP(uniqueName("tcp-pregenerated-reject"))
			tcpWithBadSecret.Spec.Security.PKI = kamajiv1alpha1.PKISpec{
				CA: &kamajiv1alpha1.PKICertificate{
					SecretRef: corev1.LocalObjectReference{Name: "non-existent-ca"},
				},
			}

			err := k8sClient.Create(context.Background(), tcpWithBadSecret)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("not found"))

			_ = k8sClient.Delete(context.Background(), tcpWithBadSecret)
		})

		It("should allow certSANs when only the CA is provided", func() {
			tcp.Spec.NetworkProfile.CertSANs = []string{"custom.example.com"}

			createTCP(tcp)
		})

		It("should reject certSANs when apiServer is provided", func() {
			apiSecret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      uniqueName("pregen-api-cert"),
					Namespace: "default",
				},
				Type: corev1.SecretTypeTLS,
				Data: caSecret.Data,
			}
			createSecret(apiSecret)

			tcp.Spec.Security.PKI.APIServer = &kamajiv1alpha1.PKICertificate{
				SecretRef: corev1.LocalObjectReference{Name: apiSecret.Name},
			}
			tcp.Spec.NetworkProfile.CertSANs = []string{"custom.example.com"}

			err := k8sClient.Create(context.Background(), tcp)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("networkProfile.certSANs cannot be set when security.pki.apiServer is provided"))

			_ = k8sClient.Delete(context.Background(), tcp)
		})
	})

	Context("using a full provided PKI set", func() {
		It("should reach Ready with ca, apiServer, kubeletClient, frontProxyCA, frontProxyClient and serviceAccount", func() {
			tcpName := uniqueName("tcp-pki-full")
			caSecretName := uniqueName("pregen-full-ca")
			apiSecretName := uniqueName("pregen-full-api")
			kubeletSecretName := uniqueName("pregen-full-kubelet-client")
			frontProxyCASecretName := uniqueName("pregen-full-front-proxy-ca")
			frontProxyClientSecretName := uniqueName("pregen-full-front-proxy-client")
			saSecretName := uniqueName("pregen-full-sa")

			ca := mustGenerateCA("tcp-full-ca")
			frontProxyCA := mustGenerateCA("tcp-full-front-proxy-ca")
			apiServer := mustGenerateLeaf(
				ca,
				"kube-apiserver",
				[]x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
				[]string{"kubernetes", "kubernetes.default", "kubernetes.default.svc", "kubernetes.default.svc.cluster.local", tcpName + ".default.svc"},
				[]net.IP{net.ParseIP("172.18.0.3"), net.ParseIP("10.96.0.1")},
			)
			kubeletClient := mustGenerateLeaf(
				ca,
				"kube-apiserver-kubelet-client",
				[]x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
				nil,
				nil,
			)
			frontProxyClient := mustGenerateLeaf(
				frontProxyCA,
				"front-proxy-client",
				[]x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
				nil,
				nil,
			)
			saKey := mustGenerateServiceAccountKey()

			createSecret(newTLSSecret(caSecretName, ca))
			createSecret(newTLSSecret(apiSecretName, apiServer))
			createSecret(newTLSSecret(kubeletSecretName, kubeletClient))
			createSecret(newTLSSecret(frontProxyCASecretName, frontProxyCA))
			createSecret(newTLSSecret(frontProxyClientSecretName, frontProxyClient))
			createSecret(newServiceAccountSecret(saSecretName, saKey))

			tcp := baseProvidedTCP(tcpName)
			tcp.Spec.Security.PKI = kamajiv1alpha1.PKISpec{
				CA: &kamajiv1alpha1.PKICertificate{
					SecretRef: corev1.LocalObjectReference{Name: caSecretName},
				},
				APIServer: &kamajiv1alpha1.PKICertificate{
					SecretRef: corev1.LocalObjectReference{Name: apiSecretName},
				},
				KubeletClient: &kamajiv1alpha1.PKICertificate{
					SecretRef: corev1.LocalObjectReference{Name: kubeletSecretName},
				},
				FrontProxyCA: &kamajiv1alpha1.PKICertificate{
					SecretRef: corev1.LocalObjectReference{Name: frontProxyCASecretName},
				},
				FrontProxyClient: &kamajiv1alpha1.PKICertificate{
					SecretRef: corev1.LocalObjectReference{Name: frontProxyClientSecretName},
				},
				ServiceAccount: &kamajiv1alpha1.PKICertificate{
					SecretRef: corev1.LocalObjectReference{Name: saSecretName},
				},
			}
			createTCP(tcp)

			StatusMustEqualTo(tcp, kamajiv1alpha1.VersionReady)
			ReadyConditionMustEqualTo(tcp, metav1.ConditionTrue, string(kamajiv1alpha1.VersionReady))

			Expect(k8sClient.Get(context.Background(), client.ObjectKeyFromObject(tcp), tcp)).To(Succeed())
			Expect(tcp.Status.Certificates.CA.SecretName).To(Equal(tcpName + "-ca"))
			Expect(tcp.Status.Certificates.APIServer.SecretName).To(Equal(tcpName + "-api-server-certificate"))
			Expect(tcp.Status.Certificates.APIServerKubeletClient.SecretName).To(Equal(tcpName + "-api-server-kubelet-client-certificate"))
			Expect(tcp.Status.Certificates.FrontProxyCA.SecretName).To(Equal(tcpName + "-front-proxy-ca-certificate"))
			Expect(tcp.Status.Certificates.FrontProxyClient.SecretName).To(Equal(tcpName + "-front-proxy-client-certificate"))
			Expect(tcp.Status.Certificates.SA.SecretName).To(Equal(tcpName + "-sa-certificate"))

			managedAPI := &corev1.Secret{}
			Expect(k8sClient.Get(context.Background(), types.NamespacedName{
				Name:      tcp.Status.Certificates.APIServer.SecretName,
				Namespace: tcp.Namespace,
			}, managedAPI)).To(Succeed())
			Expect(managedAPI.Data[kubeadmconstants.APIServerCertName]).To(Equal(apiServer.certPEM))
			Expect(managedAPI.Data[kubeadmconstants.APIServerKeyName]).To(Equal(apiServer.keyPEM))
		})

		It("should reject apiServer without ca", func() {
			ca := mustGenerateCA("tcp-api-without-ca")
			apiServer := mustGenerateLeaf(ca, "kube-apiserver", []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, nil, []net.IP{net.ParseIP("172.18.0.3")})
			apiSecretName := uniqueName("pregen-api-only")
			createSecret(newTLSSecret(apiSecretName, apiServer))

			tcp := baseProvidedTCP(uniqueName("tcp-api-without-ca"))
			tcp.Spec.Security.PKI = kamajiv1alpha1.PKISpec{
				APIServer: &kamajiv1alpha1.PKICertificate{
					SecretRef: corev1.LocalObjectReference{Name: apiSecretName},
				},
			}

			err := k8sClient.Create(context.Background(), tcp)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("apiServer requires ca"))
		})

		It("should reject kubeletClient without ca", func() {
			ca := mustGenerateCA("tcp-kubelet-without-ca")
			kubeletClient := mustGenerateLeaf(ca, "kube-apiserver-kubelet-client", []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, nil, nil)
			kubeletSecretName := uniqueName("pregen-kubelet-only")
			createSecret(newTLSSecret(kubeletSecretName, kubeletClient))

			tcp := baseProvidedTCP(uniqueName("tcp-kubelet-without-ca"))
			tcp.Spec.Security.PKI = kamajiv1alpha1.PKISpec{
				KubeletClient: &kamajiv1alpha1.PKICertificate{
					SecretRef: corev1.LocalObjectReference{Name: kubeletSecretName},
				},
			}

			err := k8sClient.Create(context.Background(), tcp)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("kubeletClient requires ca"))
		})

		It("should reject frontProxyClient without frontProxyCA", func() {
			frontProxyCA := mustGenerateCA("tcp-fp-without-ca")
			frontProxyClient := mustGenerateLeaf(frontProxyCA, "front-proxy-client", []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, nil, nil)
			frontProxyClientSecretName := uniqueName("pregen-fp-client-only")
			createSecret(newTLSSecret(frontProxyClientSecretName, frontProxyClient))

			tcp := baseProvidedTCP(uniqueName("tcp-fp-without-ca"))
			tcp.Spec.Security.PKI = kamajiv1alpha1.PKISpec{
				FrontProxyClient: &kamajiv1alpha1.PKICertificate{
					SecretRef: corev1.LocalObjectReference{Name: frontProxyClientSecretName},
				},
			}

			err := k8sClient.Create(context.Background(), tcp)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("frontProxyClient requires frontProxyCA"))
		})
	})

	Context("PKI immutability", func() {
		It("should reject setting, unsetting or changing ca after creation", func() {
			ca := mustGenerateCA("tcp-ca-immutable")
			caSecretName := uniqueName("pregen-ca-immutable")
			otherCASecretName := uniqueName("pregen-ca-immutable-other")
			createSecret(newTLSSecret(caSecretName, ca))
			createSecret(newTLSSecret(otherCASecretName, mustGenerateCA("tcp-ca-immutable-other")))

			tcp := baseProvidedTCP(uniqueName("tcp-ca-immutable"))
			tcp.Spec.Security.PKI = kamajiv1alpha1.PKISpec{
				CA: &kamajiv1alpha1.PKICertificate{
					SecretRef: corev1.LocalObjectReference{Name: caSecretName},
				},
			}
			createTCP(tcp)
			StatusMustEqualTo(tcp, kamajiv1alpha1.VersionReady)

			Expect(k8sClient.Get(context.Background(), client.ObjectKeyFromObject(tcp), tcp)).To(Succeed())
			tcp.Spec.Security.PKI.CA.SecretRef.Name = otherCASecretName
			err := k8sClient.Update(context.Background(), tcp)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(Or(
				ContainSubstring("security.pki.ca is immutable"),
				ContainSubstring("security.pki.ca"),
			))

			Expect(k8sClient.Get(context.Background(), client.ObjectKeyFromObject(tcp), tcp)).To(Succeed())
			tcp.Spec.Security.PKI.CA = nil
			err = k8sClient.Update(context.Background(), tcp)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("security.pki.ca cannot be set or unset at runtime"))

			withoutCA := baseProvidedTCP(uniqueName("tcp-ca-set-later"))
			createTCP(withoutCA)
			StatusMustEqualTo(withoutCA, kamajiv1alpha1.VersionReady)

			Expect(k8sClient.Get(context.Background(), client.ObjectKeyFromObject(withoutCA), withoutCA)).To(Succeed())
			withoutCA.Spec.Security.PKI.CA = &kamajiv1alpha1.PKICertificate{
				SecretRef: corev1.LocalObjectReference{Name: caSecretName},
			}
			err = k8sClient.Update(context.Background(), withoutCA)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("security.pki.ca cannot be set or unset at runtime"))
		})

		It("should reject setting, unsetting or changing frontProxyCA after creation", func() {
			frontProxyCA := mustGenerateCA("tcp-fpca-immutable")
			fpcaSecretName := uniqueName("pregen-fpca-immutable")
			otherFPCASecretName := uniqueName("pregen-fpca-immutable-other")
			createSecret(newTLSSecret(fpcaSecretName, frontProxyCA))
			createSecret(newTLSSecret(otherFPCASecretName, mustGenerateCA("tcp-fpca-immutable-other")))

			tcp := baseProvidedTCP(uniqueName("tcp-fpca-immutable"))
			tcp.Spec.Security.PKI = kamajiv1alpha1.PKISpec{
				FrontProxyCA: &kamajiv1alpha1.PKICertificate{
					SecretRef: corev1.LocalObjectReference{Name: fpcaSecretName},
				},
			}
			createTCP(tcp)
			StatusMustEqualTo(tcp, kamajiv1alpha1.VersionReady)

			Expect(k8sClient.Get(context.Background(), client.ObjectKeyFromObject(tcp), tcp)).To(Succeed())
			tcp.Spec.Security.PKI.FrontProxyCA.SecretRef.Name = otherFPCASecretName
			err := k8sClient.Update(context.Background(), tcp)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(Or(
				ContainSubstring("security.pki.frontProxyCA is immutable"),
				ContainSubstring("security.pki.frontProxyCA"),
			))

			Expect(k8sClient.Get(context.Background(), client.ObjectKeyFromObject(tcp), tcp)).To(Succeed())
			tcp.Spec.Security.PKI.FrontProxyCA = nil
			err = k8sClient.Update(context.Background(), tcp)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("security.pki.frontProxyCA cannot be set or unset at runtime"))
		})

		It("should reject setting, unsetting or changing serviceAccount after creation", func() {
			saSecretName := uniqueName("pregen-sa-immutable")
			otherSASecretName := uniqueName("pregen-sa-immutable-other")
			createSecret(newServiceAccountSecret(saSecretName, mustGenerateServiceAccountKey()))
			createSecret(newServiceAccountSecret(otherSASecretName, mustGenerateServiceAccountKey()))

			tcp := baseProvidedTCP(uniqueName("tcp-sa-immutable"))
			tcp.Spec.Security.PKI = kamajiv1alpha1.PKISpec{
				ServiceAccount: &kamajiv1alpha1.PKICertificate{
					SecretRef: corev1.LocalObjectReference{Name: saSecretName},
				},
			}
			createTCP(tcp)
			StatusMustEqualTo(tcp, kamajiv1alpha1.VersionReady)

			Expect(k8sClient.Get(context.Background(), client.ObjectKeyFromObject(tcp), tcp)).To(Succeed())
			tcp.Spec.Security.PKI.ServiceAccount.SecretRef.Name = otherSASecretName
			err := k8sClient.Update(context.Background(), tcp)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(Or(
				ContainSubstring("security.pki.serviceAccount is immutable"),
				ContainSubstring("security.pki.serviceAccount"),
			))

			Expect(k8sClient.Get(context.Background(), client.ObjectKeyFromObject(tcp), tcp)).To(Succeed())
			tcp.Spec.Security.PKI.ServiceAccount = nil
			err = k8sClient.Update(context.Background(), tcp)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("security.pki.serviceAccount cannot be set or unset at runtime"))
		})
	})
})
