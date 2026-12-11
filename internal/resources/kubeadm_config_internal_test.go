// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package resources

import (
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	kubeadmapi "k8s.io/kubernetes/cmd/kubeadm/app/apis/kubeadm"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
)

func TestCanonicalSAN(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "IPv4 unchanged", in: "10.96.0.1", want: "10.96.0.1"},
		{name: "compressed IPv6 unchanged", in: "2001:db8::1", want: "2001:db8::1"},
		{name: "expanded IPv6 collapses to canonical form", in: "2001:db8:0:0:0:0:0:1", want: "2001:db8::1"},
		{name: "uppercase IPv6 lowercased", in: "2001:DB8::1", want: "2001:db8::1"},
		{name: "IPv4-mapped IPv6 collapses to IPv4", in: "::ffff:10.96.0.1", want: "10.96.0.1"},
		{name: "DNS name passes through", in: "tcp.default.svc", want: "tcp.default.svc"},
		{name: "non-IP string passes through", in: "localhost", want: "localhost"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := canonicalSAN(tt.in); got != tt.want {
				t.Fatalf("canonicalSAN(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestMergeCertSANs(t *testing.T) {
	tests := []struct {
		name       string
		management string
		certSANs   []string
		additional []string
		want       []string
	}{
		{
			name:       "single-stack adds nothing (service IP equals management address)",
			management: "10.96.0.1",
			certSANs:   []string{"127.0.0.1", "localhost", "tcp.default.svc"},
			additional: []string{"10.96.0.1"},
			want:       []string{"127.0.0.1", "localhost", "tcp.default.svc"},
		},
		{
			name:       "dual-stack appends the secondary family IP",
			management: "10.96.0.1",
			certSANs:   []string{"127.0.0.1", "localhost"},
			additional: []string{"10.96.0.1", "2001:db8::1"},
			want:       []string{"127.0.0.1", "localhost", "2001:db8::1"},
		},
		{
			name:       "secondary IP already present in a different textual form is not duplicated",
			management: "10.96.0.1",
			certSANs:   []string{"2001:db8:0:0:0:0:0:1"},
			additional: []string{"10.96.0.1", "2001:db8::1"},
			want:       []string{"2001:db8:0:0:0:0:0:1"},
		},
		{
			name:       "LoadBalancer ingress IPs are appended once",
			management: "192.0.2.10",
			certSANs:   []string{"192.0.2.10"},
			additional: []string{"10.96.0.1", "2001:db8::1", "192.0.2.10"},
			want:       []string{"192.0.2.10", "10.96.0.1", "2001:db8::1"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := mergeCertSANs(tt.management, tt.certSANs, tt.additional)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("mergeCertSANs(%q, %v, %v) = %v, want %v", tt.management, tt.certSANs, tt.additional, got, tt.want)
			}
		})
	}
}

// TestKubeadmConfigResource_KeyAlgorithm covers the path every kubeadm-minted
// key takes: the resource stores the configured algorithm in the kubeadm
// ConfigMap, and the certificate resources read it back from there.
func TestKubeadmConfigResource_KeyAlgorithm(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := kamajiv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("adding kamaji scheme: %v", err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatalf("adding corev1 scheme: %v", err)
	}

	for _, tc := range []struct {
		configured kubeadmapi.EncryptionAlgorithmType
		want       kubeadmapi.EncryptionAlgorithmType
	}{
		{configured: "", want: kubeadmapi.EncryptionAlgorithmRSA2048},
		{configured: kubeadmapi.EncryptionAlgorithmRSA4096, want: kubeadmapi.EncryptionAlgorithmRSA4096},
	} {
		t.Run(string(tc.want), func(t *testing.T) {
			ctx := t.Context()
			tcp := &kamajiv1alpha1.TenantControlPlane{
				ObjectMeta: metav1.ObjectMeta{Name: "tcp", Namespace: "ns", UID: types.UID("tcp-uid")},
				Status:     kamajiv1alpha1.TenantControlPlaneStatus{ControlPlaneEndpoint: "10.0.0.1:6443"},
			}
			svc := &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{Name: tcp.Name, Namespace: tcp.Namespace},
				Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP, ClusterIP: "10.0.0.1"},
			}
			c := fakeclient.NewClientBuilder().WithScheme(scheme).WithObjects(tcp, svc).Build()

			r := &KubeadmConfigResource{Client: c, ETCDs: []string{"https://etcd:2379"}, KeyAlgorithm: tc.configured}
			if err := r.Define(ctx, tcp); err != nil {
				t.Fatalf("Define: %v", err)
			}
			if _, err := r.CreateOrUpdate(ctx, tcp); err != nil {
				t.Fatalf("CreateOrUpdate: %v", err)
			}
			if err := r.UpdateTenantControlPlaneStatus(ctx, tcp); err != nil {
				t.Fatalf("UpdateTenantControlPlaneStatus: %v", err)
			}

			stored, err := getStoredKubeadmConfiguration(ctx, c, t.TempDir(), tcp)
			if err != nil {
				t.Fatalf("getStoredKubeadmConfiguration: %v", err)
			}
			if got := stored.InitConfiguration.EncryptionAlgorithm; got != tc.want {
				t.Errorf("stored EncryptionAlgorithm = %q, want %q", got, tc.want)
			}
		})
	}
}
