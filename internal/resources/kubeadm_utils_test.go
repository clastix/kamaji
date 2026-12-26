// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package resources

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	clientcmdapiv1 "k8s.io/client-go/tools/clientcmd/api/v1"
	bootstrapapi "k8s.io/cluster-bootstrap/token/api"
	kubeadmconstants "k8s.io/kubernetes/cmd/kubeadm/app/constants"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/yaml"

	"github.com/clastix/kamaji/api/v1alpha1"
	"github.com/clastix/kamaji/internal/kubeadm"
	"github.com/clastix/kamaji/internal/utilities"
)

// kubeadmUtilsTestScheme returns a scheme that knows the types used by
// GetKubeadmManifestDeps.
func kubeadmUtilsTestScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("adding v1alpha1 to scheme: %v", err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatalf("adding corev1 to scheme: %v", err)
	}

	return scheme
}

// TestGetKubeadmManifestDepsCoreDNSImageTag verifies that setting only the
// CoreDNS ImageTag (leaving the repository empty) is honoured: the resulting
// kubeadm configuration must carry the tag in CoreDNSOptions.
func TestGetKubeadmManifestDepsCoreDNSImageTag(t *testing.T) {
	tcp := &v1alpha1.TenantControlPlane{}
	tcp.SetName("test-tcp")
	tcp.SetNamespace("default")
	tcp.Spec.Kubernetes.Version = "v1.28.0"
	tcp.Spec.NetworkProfile.PodCIDR = "10.244.0.0/16"    //nolint:staticcheck // intentional use of deprecated field
	tcp.Spec.NetworkProfile.ServiceCIDR = "10.96.0.0/12" //nolint:staticcheck // intentional use of deprecated field
	tcp.Spec.NetworkProfile.DNSServiceIPs = []string{"10.96.0.10"}
	tcp.Spec.NetworkProfile.CertSANs = []string{"test-tcp.default.svc"}
	tcp.Spec.NetworkProfile.Port = 6443
	tcp.Spec.Kubernetes.Kubelet.ConfigurationJSONPatches = v1alpha1.JSONPatches{
		{
			Op:   "replace",
			Path: "/cgroupDriver",
			Value: &apiextensionsv1.JSON{
				Raw: []byte(`"cgroupfs"`),
			},
		},
	}
	tcp.Status.ControlPlaneEndpoint = "1.2.3.4:6443"
	tcp.Status.KubeadmConfig.ConfigmapName = "test-tcp-kubeadm-config"
	tcp.Status.KubeConfig.Admin.SecretName = "test-tcp-admin-conf"

	// Only the tag is set: the bug silently drops it because the guard
	// wrongly checks ImageRepository.
	tcp.Spec.Addons.CoreDNS = &v1alpha1.AddonSpec{}
	tcp.Spec.Addons.CoreDNS.ImageTag = "v1.11.0"

	stored, err := kubeadm.CreateKubeadmInitConfiguration(kubeadm.Parameters{
		TenantControlPlaneName:          tcp.GetName(),
		TenantControlPlaneNamespace:     tcp.GetNamespace(),
		TenantControlPlaneEndpoint:      "1.2.3.4:6443",
		TenantControlPlaneAddress:       "1.2.3.4",
		TenantControlPlaneCertSANs:      []string{"test-tcp.default.svc"},
		TenantControlPlanePort:          6443,
		TenantControlPlaneClusterDomain: "cluster.local",
		TenantControlPlanePodCIDR:       []string{"10.244.0.0/16"},
		TenantControlPlaneServiceCIDR:   []string{"10.96.0.0/12"},
		TenantDNSServiceIPs:             []string{"10.96.0.10"},
		TenantControlPlaneVersion:       "v1.28.0",
		TenantControlPlaneCGroupDriver:  "cgroupfs",
		ETCDs:                           []string{"https://etcd.default.svc:2379"},
	})
	if err != nil {
		t.Fatalf("creating stored kubeadm configuration: %v", err)
	}
	data, err := kubeadm.GetKubeadmInitConfigurationMap(*stored)
	if err != nil {
		t.Fatalf("mapping stored kubeadm configuration: %v", err)
	}

	configMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: tcp.GetNamespace(),
			Name:      tcp.Status.KubeadmConfig.ConfigmapName,
		},
		Data: data,
	}

	// A well-formed kubeconfig that clientcmd can parse; it is never dialled.
	kubeconfig := &clientcmdapiv1.Config{
		APIVersion:     "v1",
		Kind:           "Config",
		CurrentContext: "test",
		Clusters:       []clientcmdapiv1.NamedCluster{{Name: "test", Cluster: clientcmdapiv1.Cluster{Server: "https://127.0.0.1:6443"}}},
		Contexts:       []clientcmdapiv1.NamedContext{{Name: "test", Context: clientcmdapiv1.Context{Cluster: "test", AuthInfo: "test"}}},
		AuthInfos:      []clientcmdapiv1.NamedAuthInfo{{Name: "test", AuthInfo: clientcmdapiv1.AuthInfo{}}},
	}
	raw, err := yaml.Marshal(kubeconfig)
	if err != nil {
		t.Fatalf("marshalling kubeconfig: %v", err)
	}
	kubeconfigSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: tcp.GetNamespace(),
			Name:      tcp.Status.KubeConfig.Admin.SecretName,
		},
		Data: map[string][]byte{
			kubeadmconstants.SuperAdminKubeConfigFileName: raw,
		},
	}

	cl := fake.NewClientBuilder().
		WithScheme(kubeadmUtilsTestScheme(t)).
		WithObjects(configMap, kubeconfigSecret).
		Build()

	ctx := context.Background()
	_, config, err := GetKubeadmManifestDeps(ctx, cl, tcp)
	if err != nil {
		t.Fatalf("GetKubeadmManifestDeps: %v", err)
	}
	opts := config.Parameters.CoreDNSOptions
	if opts == nil {
		t.Fatalf("expected CoreDNSOptions to be set, got nil")
	}
	if opts.Tag != "v1.11.0" {
		t.Errorf("expected CoreDNSOptions.Tag to be %q, got %q (custom ImageTag was dropped)", "v1.11.0", opts.Tag)
	}
}

// clusterInfoForServer builds the tenant cluster-info ConfigMap the way the bootstrap token phase
// publishes it: a kubeconfig whose only cluster points at the given API server.
func clusterInfoForServer(t *testing.T, server string) *corev1.ConfigMap {
	t.Helper()

	bootstrapConfig := &clientcmdapi.Config{
		Clusters: map[string]*clientcmdapi.Cluster{
			"": {
				Server:                   server,
				CertificateAuthorityData: []byte("test-ca"),
			},
		},
	}

	raw, err := clientcmd.Write(*bootstrapConfig)
	require.NoError(t, err)

	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: bootstrapapi.ConfigMapClusterInfo, Namespace: metav1.NamespacePublic},
		Data:       map[string]string{bootstrapapi.KubeConfigKey: string(raw)},
	}
}

// TestClusterInfoOutdated validates the gate of the bootstrap token phase. The checksum it compares
// against the status is computed from the very same ConfigMap, hence it can never detect that the
// control plane endpoint changed: without validating the published API server a tenant keeps
// bootstrapping against an address the control plane no longer uses.
func TestClusterInfoOutdated(t *testing.T) {
	const (
		currentServer = "https://10.0.0.1:6443"
		staleServer   = "https://10.0.0.9:6443"
	)

	current := clusterInfoForServer(t, currentServer)
	stale := clusterInfoForServer(t, staleServer)

	t.Run("up to date", func(t *testing.T) {
		checksum, outdated := clusterInfoOutdated(current, utilities.CalculateMapChecksum(current.Data), currentServer)

		require.False(t, outdated)
		require.Equal(t, utilities.CalculateMapChecksum(current.Data), checksum)
	})

	t.Run("endpoint changed", func(t *testing.T) {
		// The stored checksum matches the live ConfigMap, only the published API server is stale:
		// the state a tenant is left in after an advertise address change.
		checksum, outdated := clusterInfoOutdated(stale, utilities.CalculateMapChecksum(stale.Data), currentServer)

		require.True(t, outdated, "a cluster-info advertising a previous endpoint must be rewritten")
		require.Equal(t, utilities.CalculateMapChecksum(stale.Data), checksum)
	})

	t.Run("content drift", func(t *testing.T) {
		_, outdated := clusterInfoOutdated(current, "an-older-checksum", currentServer)

		require.True(t, outdated)
	})

	t.Run("missing kubeconfig", func(t *testing.T) {
		empty := &corev1.ConfigMap{}

		_, outdated := clusterInfoOutdated(empty, utilities.CalculateMapChecksum(empty.Data), currentServer)

		require.True(t, outdated)
	})
}
