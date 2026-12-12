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
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	pointer "k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
)

func generateTestCertificate() (certPEM, keyPEM []byte) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}

	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject: pkix.Name{
			Organization: []string{"Test CA"},
			CommonName:   "Test CA",
		},
		NotBefore:             time.Now(),
		NotAfter:              time.Now().Add(365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}

	certDER, err := x509.CreateCertificate(rand.Reader, &template, &template, &privateKey.PublicKey, privateKey)
	if err != nil {
		panic(err)
	}

	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(privateKey)})

	return certPEM, keyPEM
}

var _ = Describe("Deploy TenantControlPlane with provided PKI certificates", func() {
	Context("using a provided CA certificate", func() {
		var (
			tcp      *kamajiv1alpha1.TenantControlPlane
			caSecret *corev1.Secret
		)

		BeforeEach(func() {
			caCertData, caKeyData := generateTestCertificate()

			caSecret = &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "pregen-ca-cert",
					Namespace: "default",
				},
				Type: corev1.SecretTypeTLS,
				Data: map[string][]byte{
					corev1.TLSCertKey:       caCertData,
					corev1.TLSPrivateKeyKey: caKeyData,
				},
			}

			tcp = &kamajiv1alpha1.TenantControlPlane{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "tcp-pregenerated",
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
					Security: kamajiv1alpha1.SecuritySpec{
						PKI: kamajiv1alpha1.PKISpec{
							CA: &kamajiv1alpha1.PKICertificate{
								SecretRef: corev1.LocalObjectReference{Name: "pregen-ca-cert"},
							},
						},
					},
				},
			}
		})

		JustBeforeEach(func() {
			Expect(k8sClient.Create(context.Background(), caSecret)).To(Succeed())
			DeferCleanup(func() {
				Expect(k8sClient.Delete(context.Background(), caSecret)).To(Succeed())
			})
		})

		It("should deploy successfully with a provided CA certificate", func() {
			Expect(k8sClient.Create(context.Background(), tcp)).To(Succeed())
			DeferCleanup(func() {
				Expect(k8sClient.Delete(context.Background(), tcp)).To(Succeed())
			})

			Eventually(func() string {
				namespacedName := types.NamespacedName{Name: tcp.Name, Namespace: tcp.Namespace}
				_ = k8sClient.Get(context.Background(), namespacedName, tcp)
				if tcp.Status.Certificates.CA.SecretName != "" {
					return tcp.Status.Certificates.CA.SecretName
				}

				return ""
			}, "2m", "5s").Should(Equal("tcp-pregenerated-ca"))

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
			Expect(k8sClient.Create(context.Background(), tcp)).To(Succeed())
			DeferCleanup(func() {
				Expect(k8sClient.Delete(context.Background(), tcp)).To(Succeed())
			})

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
			tcpWithBadSecret := &kamajiv1alpha1.TenantControlPlane{
				ObjectMeta: metav1.ObjectMeta{
					Name:      fmt.Sprintf("tcp-pregenerated-reject-%d", time.Now().UnixNano()),
					Namespace: "default",
				},
				Spec: tcp.Spec,
			}
			tcpWithBadSecret.Spec.Security.PKI.CA.SecretRef.Name = "non-existent-ca"

			err := k8sClient.Create(context.Background(), tcpWithBadSecret)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("not found"))

			_ = k8sClient.Delete(context.Background(), tcpWithBadSecret)
		})

		It("should allow certSANs when only the CA is provided", func() {
			tcp.Spec.NetworkProfile.CertSANs = []string{"custom.example.com"}

			Expect(k8sClient.Create(context.Background(), tcp)).To(Succeed())
			DeferCleanup(func() {
				Expect(k8sClient.Delete(context.Background(), tcp)).To(Succeed())
			})
		})

		It("should reject certSANs when apiServer is provided", func() {
			apiSecret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "pregen-api-cert",
					Namespace: "default",
				},
				Type: corev1.SecretTypeTLS,
				Data: caSecret.Data,
			}
			Expect(k8sClient.Create(context.Background(), apiSecret)).To(Succeed())
			DeferCleanup(func() {
				Expect(k8sClient.Delete(context.Background(), apiSecret)).To(Succeed())
			})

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
})
