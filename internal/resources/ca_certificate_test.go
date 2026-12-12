// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package resources

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	kubeadmconstants "k8s.io/kubernetes/cmd/kubeadm/app/constants"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
	"github.com/clastix/kamaji/internal/kubeadm"
	"github.com/clastix/kamaji/internal/utilities"
)

func TestCACertificate_ProvidedUnchangedDoesNotRotate(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := kamajiv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	tmpDirectory := t.TempDir()
	config, err := kubeadm.CreateKubeadmInitConfiguration(kubeadm.Parameters{
		TenantControlPlaneName:          "test-tcp",
		TenantControlPlaneNamespace:     "default",
		TenantControlPlaneAddress:       "192.0.2.1",
		TenantControlPlanePort:          6443,
		TenantControlPlaneClusterDomain: "cluster.local",
		TenantControlPlanePodCIDR:       []string{"10.244.0.0/16"},
		TenantControlPlaneServiceCIDR:   []string{"10.96.0.0/12"},
		TenantControlPlaneVersion:       "v1.36.1",
		ETCDs:                           []string{"http://etcd.default.svc:2379"},
	})
	if err != nil {
		t.Fatal(err)
	}
	config.InitConfiguration.CertificatesDir = tmpDirectory

	ca, err := kubeadm.GenerateCACertificatePrivateKeyPair(kubeadmconstants.CACertAndKeyBaseName, config)
	if err != nil {
		t.Fatal(err)
	}

	const (
		tcpName    = "test-tcp"
		sourceName = "provided-ca"
	)

	source := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: sourceName, Namespace: "default"},
		Type:       corev1.SecretTypeTLS,
		Data: map[string][]byte{
			corev1.TLSCertKey:       ca.Certificate,
			corev1.TLSPrivateKeyKey: ca.PrivateKey,
		},
	}

	managedData := map[string][]byte{
		kubeadmconstants.CACertName: ca.Certificate,
		kubeadmconstants.CAKeyName:  ca.PrivateKey,
		corev1.TLSCertKey:           ca.Certificate,
		corev1.TLSPrivateKeyKey:     ca.PrivateKey,
	}
	statusReady := kamajiv1alpha1.VersionReady
	tcp := &kamajiv1alpha1.TenantControlPlane{
		ObjectMeta: metav1.ObjectMeta{Name: tcpName, Namespace: "default", UID: "tcp-uid"},
		Spec: kamajiv1alpha1.TenantControlPlaneSpec{
			Security: kamajiv1alpha1.SecuritySpec{
				PKI: kamajiv1alpha1.PKISpec{
					CA: &kamajiv1alpha1.PKICertificate{
						SecretRef: corev1.LocalObjectReference{Name: sourceName},
					},
				},
			},
		},
		Status: kamajiv1alpha1.TenantControlPlaneStatus{
			Kubernetes: kamajiv1alpha1.KubernetesStatus{
				Version: kamajiv1alpha1.KubernetesVersion{Status: &statusReady},
			},
		},
	}

	managed := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: tcpName + "-ca", Namespace: "default", UID: "managed-uid"},
		Data:       managedData,
	}
	utilities.SetObjectChecksum(managed, managed.Data)
	if err := controllerutil.SetControllerReference(tcp, managed, scheme); err != nil {
		t.Fatal(err)
	}
	tcp.Status.Certificates.CA = kamajiv1alpha1.CertificatePrivateKeyPairStatus{
		SecretName: managed.Name,
		Checksum:   utilities.GetObjectChecksum(managed),
	}

	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(source, managed).Build()
	resource := &CACertificate{Client: fakeClient, TmpDirectory: tmpDirectory}
	if err := resource.Define(ctx, tcp); err != nil {
		t.Fatal(err)
	}

	result, err := resource.CreateOrUpdate(ctx, tcp)
	if err != nil {
		t.Fatal(err)
	}
	if result != controllerutil.OperationResultNone {
		t.Fatalf("expected OperationResultNone for unchanged provided CA, got %s", result)
	}
	if resource.isRotatingCA {
		t.Fatal("unchanged provided CA must not set isRotatingCA")
	}
	if resource.ShouldStatusBeUpdated(ctx, tcp) {
		t.Fatal("unchanged provided CA must not require a status update")
	}
}

func TestCACertificate_ProvidedChangedMarksRotating(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := kamajiv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	tmpDirectory := t.TempDir()
	config, err := kubeadm.CreateKubeadmInitConfiguration(kubeadm.Parameters{
		TenantControlPlaneName:          "test-tcp",
		TenantControlPlaneNamespace:     "default",
		TenantControlPlaneAddress:       "192.0.2.1",
		TenantControlPlanePort:          6443,
		TenantControlPlaneClusterDomain: "cluster.local",
		TenantControlPlanePodCIDR:       []string{"10.244.0.0/16"},
		TenantControlPlaneServiceCIDR:   []string{"10.96.0.0/12"},
		TenantControlPlaneVersion:       "v1.36.1",
		ETCDs:                           []string{"http://etcd.default.svc:2379"},
	})
	if err != nil {
		t.Fatal(err)
	}
	config.InitConfiguration.CertificatesDir = tmpDirectory

	oldCA, err := kubeadm.GenerateCACertificatePrivateKeyPair(kubeadmconstants.CACertAndKeyBaseName, config)
	if err != nil {
		t.Fatal(err)
	}
	newCA, err := kubeadm.GenerateCACertificatePrivateKeyPair(kubeadmconstants.CACertAndKeyBaseName, config)
	if err != nil {
		t.Fatal(err)
	}

	const (
		tcpName    = "test-tcp"
		sourceName = "provided-ca"
	)

	source := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: sourceName, Namespace: "default"},
		Type:       corev1.SecretTypeTLS,
		Data: map[string][]byte{
			corev1.TLSCertKey:       newCA.Certificate,
			corev1.TLSPrivateKeyKey: newCA.PrivateKey,
		},
	}

	managedData := map[string][]byte{
		kubeadmconstants.CACertName: oldCA.Certificate,
		kubeadmconstants.CAKeyName:  oldCA.PrivateKey,
		corev1.TLSCertKey:           oldCA.Certificate,
		corev1.TLSPrivateKeyKey:     oldCA.PrivateKey,
	}
	managed := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: tcpName + "-ca", Namespace: "default", UID: "managed-uid"},
		Data:       managedData,
	}
	utilities.SetObjectChecksum(managed, managed.Data)

	statusReady := kamajiv1alpha1.VersionReady
	tcp := &kamajiv1alpha1.TenantControlPlane{
		ObjectMeta: metav1.ObjectMeta{Name: tcpName, Namespace: "default", UID: "tcp-uid"},
		Spec: kamajiv1alpha1.TenantControlPlaneSpec{
			Security: kamajiv1alpha1.SecuritySpec{
				PKI: kamajiv1alpha1.PKISpec{
					CA: &kamajiv1alpha1.PKICertificate{
						SecretRef: corev1.LocalObjectReference{Name: sourceName},
					},
				},
			},
		},
		Status: kamajiv1alpha1.TenantControlPlaneStatus{
			Certificates: kamajiv1alpha1.CertificatesStatus{
				CA: kamajiv1alpha1.CertificatePrivateKeyPairStatus{
					SecretName: managed.Name,
					Checksum:   utilities.GetObjectChecksum(managed),
				},
			},
			Kubernetes: kamajiv1alpha1.KubernetesStatus{
				Version: kamajiv1alpha1.KubernetesVersion{Status: &statusReady},
			},
		},
	}

	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(source, managed).Build()
	resource := &CACertificate{Client: fakeClient, TmpDirectory: tmpDirectory}
	if err := resource.Define(ctx, tcp); err != nil {
		t.Fatal(err)
	}

	result, err := resource.CreateOrUpdate(ctx, tcp)
	if err != nil {
		t.Fatal(err)
	}
	if result != controllerutil.OperationResultUpdated {
		t.Fatalf("expected OperationResultUpdated for changed provided CA, got %s", result)
	}
	if !resource.isRotatingCA {
		t.Fatal("changed provided CA must set isRotatingCA")
	}
	if !resource.ShouldStatusBeUpdated(ctx, tcp) {
		t.Fatal("changed provided CA must require a status update")
	}
}
