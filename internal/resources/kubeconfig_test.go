// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package resources

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/clientcmd"
	kubeadmconstants "k8s.io/kubernetes/cmd/kubeadm/app/constants"
	kubeadmconfig "k8s.io/kubernetes/cmd/kubeadm/app/util/config"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/clastix/kamaji/api/v1alpha1"
	"github.com/clastix/kamaji/internal/kubeadm"
	"github.com/clastix/kamaji/internal/utilities"
)

// kubeconfigFixture seeds a fake cluster with the CA, the stored kubeadm configuration and the
// kubeconfig Secret a KubeconfigResource works against. The Secret is created upfront and carries an
// UID, since a missing UID is by itself a reason for the resource to regenerate the kubeconfig.
func kubeconfigFixture(t *testing.T, params kubeadm.Parameters) (client.Client, *v1alpha1.TenantControlPlane) {
	t.Helper()

	tcp := &v1alpha1.TenantControlPlane{}
	tcp.SetName("test-tcp")
	tcp.SetNamespace("default")
	tcp.SetUID("7c0f8a52-6a6c-4b55-9f0e-3f6f2d1c9b11")
	tcp.Spec.NetworkProfile.Port = params.TenantControlPlanePort
	tcp.Status.Certificates.CA.SecretName = "test-tcp-ca"
	tcp.Status.KubeadmConfig.ConfigmapName = "test-tcp-kubeadm-config"

	initConfiguration, err := kubeadmconfig.DefaultedStaticInitConfiguration()
	require.NoError(t, err)
	initConfiguration.CertificatesDir = filepath.Join(t.TempDir(), "pki")

	ca, err := kubeadm.GenerateCACertificatePrivateKeyPair(kubeadmconstants.CACertAndKeyBaseName, &kubeadm.Configuration{InitConfiguration: *initConfiguration})
	require.NoError(t, err)

	caSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: tcp.Status.Certificates.CA.SecretName, Namespace: tcp.GetNamespace()},
		Data: map[string][]byte{
			kubeadmconstants.CACertName: ca.Certificate,
			kubeadmconstants.CAKeyName:  ca.PrivateKey,
		},
	}

	configMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: tcp.Status.KubeadmConfig.ConfigmapName, Namespace: tcp.GetNamespace()},
		Data:       kubeadmConfigData(t, params),
	}

	kubeconfigSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      utilities.AddTenantPrefix("admin-kubeconfig", tcp),
			Namespace: tcp.GetNamespace(),
			UID:       types.UID("d9a1a3ba-3f3e-4b5c-8f1a-2b3c4d5e6f70"),
		},
	}

	cl := fake.NewClientBuilder().
		WithScheme(kubeadmUtilsTestScheme(t)).
		WithObjects(caSecret, configMap, kubeconfigSecret).
		Build()

	// The fake client drops nothing: without the UID the test would pass for the wrong reason.
	stored := &corev1.Secret{}
	require.NoError(t, cl.Get(context.Background(), types.NamespacedName{Namespace: kubeconfigSecret.Namespace, Name: kubeconfigSecret.Name}, stored))
	require.NotEmpty(t, stored.UID)

	return cl, tcp
}

func kubeadmConfigData(t *testing.T, params kubeadm.Parameters) map[string]string {
	t.Helper()

	config, err := kubeadm.CreateKubeadmInitConfiguration(params)
	require.NoError(t, err)

	data, err := kubeadm.GetKubeadmInitConfigurationMap(*config)
	require.NoError(t, err)

	return data
}

func updateKubeadmConfig(t *testing.T, cl client.Client, tcp *v1alpha1.TenantControlPlane, params kubeadm.Parameters) {
	t.Helper()

	ctx := context.Background()

	configMap := &corev1.ConfigMap{}
	require.NoError(t, cl.Get(ctx, types.NamespacedName{Namespace: tcp.GetNamespace(), Name: tcp.Status.KubeadmConfig.ConfigmapName}, configMap))

	configMap.Data = kubeadmConfigData(t, params)
	require.NoError(t, cl.Update(ctx, configMap))
}

// reconcileKubeconfig runs a single KubeconfigResource the way the controller does: create or
// update, then persist the status, which is what makes admin.conf and super-admin.conf share the
// very same status checksum.
func reconcileKubeconfig(t *testing.T, cl client.Client, tcp *v1alpha1.TenantControlPlane, fileName string) {
	t.Helper()

	ctx := context.Background()

	r := &KubeconfigResource{
		Client:                  cl,
		Name:                    "admin-kubeconfig",
		KubeConfigFileName:      fileName,
		TmpDirectory:            t.TempDir(),
		CertExpirationThreshold: 0,
	}

	require.NoError(t, r.Define(ctx, tcp))

	_, err := r.CreateOrUpdate(ctx, tcp)
	require.NoError(t, err)

	require.NoError(t, r.UpdateTenantControlPlaneStatus(ctx, tcp))
}

func requireKubeconfigServer(t *testing.T, cl client.Client, tcp *v1alpha1.TenantControlPlane, fileName, want string) {
	t.Helper()

	secret := &corev1.Secret{}
	require.NoError(t, cl.Get(context.Background(), types.NamespacedName{Namespace: tcp.GetNamespace(), Name: utilities.AddTenantPrefix("admin-kubeconfig", tcp)}, secret))
	require.Contains(t, secret.Data, fileName, "%s is missing from the kubeconfig Secret", fileName)

	kc, err := clientcmd.Load(secret.Data[fileName])
	require.NoError(t, err)
	require.Len(t, kc.Clusters, 1)

	for _, cluster := range kc.Clusters {
		require.Equal(t, want, cluster.Server, "%s points at the wrong API server", fileName)
	}
}

// TestKubeconfigResourcesFollowControlPlaneEndpointChange covers the propagation of a control plane
// endpoint change to the kubeconfigs. admin.conf and super-admin.conf are two resources sharing a
// Secret and a single status checksum: once the first one has been rewritten, the checksum it stamps
// on the status makes the second one look up to date, which is how a tenant is left with a
// super-admin.conf pointing at an address the control plane no longer uses.
func TestKubeconfigResourcesFollowControlPlaneEndpointChange(t *testing.T) {
	tests := []struct {
		name    string
		changes func(*kubeadm.Parameters)
	}{
		{
			name: "control plane endpoint only",
			changes: func(params *kubeadm.Parameters) {
				params.TenantControlPlaneEndpoint = "10.0.0.2:6443"
			},
		},
		{
			name: "control plane endpoint and management address",
			changes: func(params *kubeadm.Parameters) {
				params.TenantControlPlaneEndpoint = "10.0.0.2:6443"
				params.TenantControlPlaneAddress = "10.0.0.2"
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := kubeadm.Parameters{
				TenantControlPlaneName:          "test-tcp",
				TenantControlPlaneNamespace:     "default",
				TenantControlPlaneEndpoint:      "10.0.0.1:6443",
				TenantControlPlaneAddress:       "10.0.0.1",
				TenantControlPlanePort:          6443,
				TenantControlPlaneClusterDomain: "cluster.local",
				TenantControlPlanePodCIDR:       []string{"10.244.0.0/16"},
				TenantControlPlaneServiceCIDR:   []string{"10.96.0.0/12"},
				TenantControlPlaneVersion:       "v1.37.4",
				TenantControlPlaneCGroupDriver:  "cgroupfs",
				ETCDs:                           []string{"https://etcd.example:2379"},
			}

			cl, tcp := kubeconfigFixture(t, params)

			for _, fileName := range []string{AdminKubeConfigFileName, SuperAdminKubeConfigFileName} {
				reconcileKubeconfig(t, cl, tcp, fileName)
			}

			requireKubeconfigServer(t, cl, tcp, AdminKubeConfigFileName, "https://10.0.0.1:6443")
			requireKubeconfigServer(t, cl, tcp, SuperAdminKubeConfigFileName, "https://10.0.0.1:6443")

			tt.changes(&params)
			updateKubeadmConfig(t, cl, tcp, params)

			for _, fileName := range []string{AdminKubeConfigFileName, SuperAdminKubeConfigFileName} {
				reconcileKubeconfig(t, cl, tcp, fileName)
			}

			requireKubeconfigServer(t, cl, tcp, AdminKubeConfigFileName, "https://10.0.0.2:6443")
			requireKubeconfigServer(t, cl, tcp, SuperAdminKubeConfigFileName, "https://10.0.0.2:6443")
		})
	}
}
