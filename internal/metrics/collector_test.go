// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8stypes "k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
)

func TestTenantControlPlaneCollector(t *testing.T) {
	t.Parallel()

	ready := kamajiv1alpha1.VersionReady
	provisioning := kamajiv1alpha1.VersionProvisioning

	readyTCP := &kamajiv1alpha1.TenantControlPlane{ObjectMeta: metav1.ObjectMeta{Name: "ready", Namespace: "default"}}
	readyTCP.Spec.Kubernetes.Version = "v1.36.3"
	readyTCP.Spec.ControlPlane.Service.ServiceType = kamajiv1alpha1.ServiceTypeLoadBalancer
	readyTCP.Status.Kubernetes.Version.Status = &ready
	readyTCP.Status.Storage.Driver = string(kamajiv1alpha1.EtcdDriver)
	readyTCP.Status.ControlPlaneEndpoint = "203.0.113.10:6443"

	provisioningTCP := &kamajiv1alpha1.TenantControlPlane{ObjectMeta: metav1.ObjectMeta{Name: "new", Namespace: "tenants"}}
	provisioningTCP.Status.Kubernetes.Version.Status = &provisioning

	collector := NewTenantControlPlaneCollector(CollectorParams{Reader: newFakeReader(t, readyTCP, provisioningTCP), Logger: logr.Discard()})

	expected := `
# HELP kamaji_tenant_control_plane_info Identity and high-level configuration information for TenantControlPlane resources.
# TYPE kamaji_tenant_control_plane_info gauge
kamaji_tenant_control_plane_info{address="https://203.0.113.10:6443",datastore_driver="etcd",exposure_strategy="service",kubernetes_version="v1.36.3",tcp_name="ready",tcp_namespace="default"} 1
kamaji_tenant_control_plane_info{address="",datastore_driver="unknown",exposure_strategy="unknown",kubernetes_version="unknown",tcp_name="new",tcp_namespace="tenants"} 1
# HELP kamaji_tenant_control_plane_status Current status and readiness of TenantControlPlane resources.
# TYPE kamaji_tenant_control_plane_status gauge
kamaji_tenant_control_plane_status{ready="true",status="Ready",tcp_name="ready",tcp_namespace="default"} 1
kamaji_tenant_control_plane_status{ready="false",status="Provisioning",tcp_name="new",tcp_namespace="tenants"} 1
# HELP kamaji_tenant_control_planes_current Current number of TenantControlPlane resources by ready flag.
# TYPE kamaji_tenant_control_planes_current gauge
kamaji_tenant_control_planes_current{ready="false"} 1
kamaji_tenant_control_planes_current{ready="true"} 1
`

	if err := testutil.CollectAndCompare(collector, strings.NewReader(expected)); err != nil {
		t.Fatal(err)
	}
}

func TestTenantControlPlaneCollectorReportsZeroCountsWithoutObjects(t *testing.T) {
	t.Parallel()

	collector := NewTenantControlPlaneCollector(CollectorParams{Reader: newFakeReader(t), Logger: logr.Discard()})

	expected := `
# HELP kamaji_tenant_control_planes_current Current number of TenantControlPlane resources by ready flag.
# TYPE kamaji_tenant_control_planes_current gauge
kamaji_tenant_control_planes_current{ready="false"} 0
kamaji_tenant_control_planes_current{ready="true"} 0
`

	if err := testutil.CollectAndCompare(collector, strings.NewReader(expected)); err != nil {
		t.Fatal(err)
	}
}

func TestDataStoreCollector(t *testing.T) {
	t.Parallel()

	primary := &kamajiv1alpha1.DataStore{
		ObjectMeta: metav1.ObjectMeta{Name: "primary"},
		Spec:       kamajiv1alpha1.DataStoreSpec{Driver: kamajiv1alpha1.EtcdDriver},
		Status: kamajiv1alpha1.DataStoreStatus{
			Ready: true,
			Conditions: []metav1.Condition{{
				Type:   kamajiv1alpha1.DataStoreConditionValidType,
				Status: metav1.ConditionTrue,
			}},
		},
	}
	secondary := &kamajiv1alpha1.DataStore{
		ObjectMeta: metav1.ObjectMeta{Name: "secondary"},
		Spec:       kamajiv1alpha1.DataStoreSpec{Driver: kamajiv1alpha1.Driver("unsupported")},
	}

	collector := NewDataStoreCollector(CollectorParams{Reader: newFakeReader(t, primary, secondary), Logger: logr.Discard()})

	expected := `
# HELP kamaji_datastore_info Identity and high-level configuration information for DataStore resources.
# TYPE kamaji_datastore_info gauge
kamaji_datastore_info{datastore_name="primary",driver="etcd"} 1
kamaji_datastore_info{datastore_name="secondary",driver="unknown"} 1
# HELP kamaji_datastore_status Current status and readiness of DataStore resources.
# TYPE kamaji_datastore_status gauge
kamaji_datastore_status{datastore_name="primary",ready="true",status="True"} 1
kamaji_datastore_status{datastore_name="secondary",ready="false",status="Unknown"} 1
# HELP kamaji_datastores_current Current number of DataStore resources by name, ready flag and driver.
# TYPE kamaji_datastores_current gauge
kamaji_datastores_current{datastore_name="primary",driver="etcd",ready="false"} 0
kamaji_datastores_current{datastore_name="primary",driver="etcd",ready="true"} 1
kamaji_datastores_current{datastore_name="secondary",driver="unknown",ready="false"} 1
kamaji_datastores_current{datastore_name="secondary",driver="unknown",ready="true"} 0
`

	if err := testutil.CollectAndCompare(collector, strings.NewReader(expected)); err != nil {
		t.Fatal(err)
	}
}

func TestCertificateCollector(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.December, 8, 12, 0, 0, 0, time.UTC)

	store := NewCertificateStore()
	store.Upsert(UpsertCertificateParams{Secret: secretName("valid"), TenantControlPlane: "tcp-a", Strategy: CertificateStrategyX509, NotAfter: now.Add(48 * time.Hour)})
	store.Upsert(UpsertCertificateParams{Secret: secretName("expiring"), TenantControlPlane: "tcp-a", Strategy: CertificateStrategyKubeconfig, NotAfter: now.Add(time.Hour)})

	tcpA := &kamajiv1alpha1.TenantControlPlane{ObjectMeta: metav1.ObjectMeta{Name: "tcp-a", Namespace: "default"}}
	// A TenantControlPlane without certificate Secrets reports zeroed gauges.
	tcpB := &kamajiv1alpha1.TenantControlPlane{ObjectMeta: metav1.ObjectMeta{Name: "tcp-b", Namespace: "default"}}

	collector := NewCertificateCollector(CertificateCollectorParams{
		CollectorParams: CollectorParams{Reader: newFakeReader(t, tcpA, tcpB), Logger: logr.Discard()},
		Store:           store,
		Deadline:        24 * time.Hour,
		Now:             func() time.Time { return now },
	})

	expected := `
# HELP kamaji_certificates_current Current number of certificate Secrets by tcp_namespace, tcp_name, status and strategy.
# TYPE kamaji_certificates_current gauge
kamaji_certificates_current{status="expiring",strategy="kubeconfig",tcp_name="tcp-a",tcp_namespace="default"} 1
kamaji_certificates_current{status="expiring",strategy="x509",tcp_name="tcp-a",tcp_namespace="default"} 0
kamaji_certificates_current{status="invalid",strategy="kubeconfig",tcp_name="tcp-a",tcp_namespace="default"} 0
kamaji_certificates_current{status="invalid",strategy="x509",tcp_name="tcp-a",tcp_namespace="default"} 0
kamaji_certificates_current{status="valid",strategy="kubeconfig",tcp_name="tcp-a",tcp_namespace="default"} 0
kamaji_certificates_current{status="valid",strategy="x509",tcp_name="tcp-a",tcp_namespace="default"} 1
kamaji_certificates_current{status="expiring",strategy="kubeconfig",tcp_name="tcp-b",tcp_namespace="default"} 0
kamaji_certificates_current{status="expiring",strategy="x509",tcp_name="tcp-b",tcp_namespace="default"} 0
kamaji_certificates_current{status="invalid",strategy="kubeconfig",tcp_name="tcp-b",tcp_namespace="default"} 0
kamaji_certificates_current{status="invalid",strategy="x509",tcp_name="tcp-b",tcp_namespace="default"} 0
kamaji_certificates_current{status="valid",strategy="kubeconfig",tcp_name="tcp-b",tcp_namespace="default"} 0
kamaji_certificates_current{status="valid",strategy="x509",tcp_name="tcp-b",tcp_namespace="default"} 0
`

	if err := testutil.CollectAndCompare(collector, strings.NewReader(expected)); err != nil {
		t.Fatal(err)
	}
}

func TestCertificateCollectorKeepsStoreCountsWhenListFails(t *testing.T) {
	t.Parallel()

	store := NewCertificateStore()
	store.Upsert(UpsertCertificateParams{Secret: secretName("valid"), TenantControlPlane: "tcp-a", Strategy: CertificateStrategyX509, NotAfter: time.Now().Add(48 * time.Hour)})

	collector := NewCertificateCollector(CertificateCollectorParams{
		CollectorParams: CollectorParams{Reader: newFailingReader(t), Logger: logr.Discard()},
		Store:           store,
		Deadline:        time.Hour,
	})

	if got := testutil.CollectAndCount(collector); got != len(certificateStatuses)*len(certificateStrategies) {
		t.Fatalf("expected the stored TenantControlPlane gauges, got %d samples", got)
	}
}

func TestCollectorsEmitNothingWhenNotElected(t *testing.T) {
	t.Parallel()

	ready := kamajiv1alpha1.VersionReady
	tcp := &kamajiv1alpha1.TenantControlPlane{ObjectMeta: metav1.ObjectMeta{Name: "tcp", Namespace: "default"}}
	tcp.Status.Kubernetes.Version.Status = &ready

	params := CollectorParams{Reader: newFakeReader(t, tcp), Elected: make(chan struct{}), Logger: logr.Discard()}

	for name, collector := range map[string]prometheus.Collector{
		"tenantcontrolplane": NewTenantControlPlaneCollector(params),
		"datastore":          NewDataStoreCollector(params),
		"certificates":       NewCertificateCollector(CertificateCollectorParams{CollectorParams: params, Store: NewCertificateStore()}),
	} {
		if got := testutil.CollectAndCount(collector); got != 0 {
			t.Fatalf("%s: expected no samples before election, got %d", name, got)
		}
	}
}

func TestCollectorsEmitOnceElected(t *testing.T) {
	t.Parallel()

	elected := make(chan struct{})
	close(elected)

	collector := NewTenantControlPlaneCollector(CollectorParams{Reader: newFakeReader(t), Elected: elected, Logger: logr.Discard()})

	if got := testutil.CollectAndCount(collector); got != len(readyLabelValues) {
		t.Fatalf("expected the zeroed counts once elected, got %d samples", got)
	}
}

func TestCollectorsSkipWhenListFails(t *testing.T) {
	t.Parallel()

	params := CollectorParams{Reader: newFailingReader(t), Logger: logr.Discard()}

	for name, collector := range map[string]prometheus.Collector{
		"tenantcontrolplane": NewTenantControlPlaneCollector(params),
		"datastore":          NewDataStoreCollector(params),
	} {
		if got := testutil.CollectAndCount(collector); got != 0 {
			t.Fatalf("%s: expected no samples when listing fails, got %d", name, got)
		}
	}
}

func BenchmarkCertificateCollector(b *testing.B) {
	const secretsPerTenantControlPlane = 9

	for _, tenants := range []int{10, 100, 1000} {
		b.Run(fmt.Sprintf("tenants=%d", tenants), func(b *testing.B) {
			now := time.Now()
			store := NewCertificateStore()
			objects := make([]client.Object, 0, tenants)

			for i := range tenants {
				tcpName := fmt.Sprintf("tcp-%d", i)
				objects = append(objects, &kamajiv1alpha1.TenantControlPlane{ObjectMeta: metav1.ObjectMeta{Name: tcpName, Namespace: "default"}})

				for j := range secretsPerTenantControlPlane {
					store.Upsert(UpsertCertificateParams{
						Secret:             k8stypes.NamespacedName{Namespace: "default", Name: fmt.Sprintf("%s-%d", tcpName, j)},
						TenantControlPlane: tcpName,
						Strategy:           certificateStrategies[j%len(certificateStrategies)],
						NotAfter:           now.Add(48 * time.Hour),
					})
				}
			}

			collector := NewCertificateCollector(CertificateCollectorParams{
				CollectorParams: CollectorParams{Reader: newFakeReader(b, objects...), Logger: logr.Discard()},
				Store:           store,
				Deadline:        24 * time.Hour,
			})

			b.ReportAllocs()
			b.ResetTimer()

			for range b.N {
				testutil.CollectAndCount(collector)
			}
		})
	}
}

func newTestScheme(tb testing.TB) *runtime.Scheme {
	tb.Helper()

	scheme := runtime.NewScheme()
	if err := kamajiv1alpha1.AddToScheme(scheme); err != nil {
		tb.Fatalf("failed adding kamaji scheme: %v", err)
	}

	return scheme
}

func newFakeReader(tb testing.TB, objects ...client.Object) client.Reader {
	tb.Helper()

	return fake.NewClientBuilder().WithScheme(newTestScheme(tb)).WithObjects(objects...).Build()
}

func newFailingReader(tb testing.TB) client.Reader {
	tb.Helper()

	return fake.NewClientBuilder().WithScheme(newTestScheme(tb)).WithInterceptorFuncs(interceptor.Funcs{
		List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
			return errors.New("cache unavailable")
		},
	}).Build()
}
