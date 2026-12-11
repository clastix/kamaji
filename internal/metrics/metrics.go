// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrlmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
	kamajiversion "github.com/clastix/kamaji/internal"
)

const (
	ReadyLabelTrue  = "true"
	ReadyLabelFalse = "false"

	DataStoreDriverUnknown = "unknown"

	DataStoreStatusUnknown = "Unknown"
	DataStoreStatusTrue    = "True"
	DataStoreStatusFalse   = "False"

	TenantControlPlaneExposureService = "service"
	TenantControlPlaneExposureGateway = "gateway"
	TenantControlPlaneExposureUnknown = "unknown"

	TenantControlPlaneKubernetesVersionUnknown = "unknown"

	CertificateStatusValid    = "valid"
	CertificateStatusExpiring = "expiring"
	CertificateStatusInvalid  = "invalid"

	CertificateStrategyX509       = "x509"
	CertificateStrategyKubeconfig = "kubeconfig"

	kamajiNamespace = "kamaji"

	buildSubsystem              = "build"
	tenantControlPlaneSubsystem = "tenant_control_plane"
	tenantControlPlanesS        = "tenant_control_planes"
	datastoreSubsystem          = "datastore"
	datastoresSubsystem         = "datastores"
	certificatesSubsystem       = "certificates"

	metricNameInfo    = "info"
	metricNameStatus  = "status"
	metricNameCurrent = "current"

	labelTCPNamespace     = "tcp_namespace"
	labelTCPName          = "tcp_name"
	labelKubernetesVer    = "kubernetes_version"
	labelDatastoreDriver  = "datastore_driver"
	labelAddress          = "address"
	labelExposureStrategy = "exposure_strategy"
	labelStatus           = "status"
	labelReady            = "ready"
	labelDataStoreName    = "datastore_name"
	labelDriver           = "driver"
	labelStrategy         = "strategy"
	labelVersion          = "version"
	labelCommit           = "commit"
	labelDirty            = "dirty"
	labelRepo             = "repo"
	labelBuildTime        = "build_time"

	metricsRefreshTimeout = 5 * time.Second
)

// NewRefreshContext bounds the cache reads performed while serving a scrape.
func NewRefreshContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), metricsRefreshTimeout)
}

var readyLabelValues = []string{
	ReadyLabelTrue,
	ReadyLabelFalse,
}

var tenantControlPlaneStatuses = []string{
	string(kamajiv1alpha1.VersionUnknown),
	string(kamajiv1alpha1.VersionProvisioning),
	string(kamajiv1alpha1.VersionCARotating),
	string(kamajiv1alpha1.VersionUpgrading),
	string(kamajiv1alpha1.VersionMigrating),
	string(kamajiv1alpha1.VersionReady),
	string(kamajiv1alpha1.VersionNotReady),
	string(kamajiv1alpha1.VersionSleeping),
	string(kamajiv1alpha1.VersionWriteLimited),
}

var datastoreDrivers = []string{
	string(kamajiv1alpha1.EtcdDriver),
	string(kamajiv1alpha1.KineMySQLDriver),
	string(kamajiv1alpha1.KinePostgreSQLDriver),
	string(kamajiv1alpha1.KineNatsDriver),
	DataStoreDriverUnknown,
}

var certificateStatuses = []string{
	CertificateStatusValid,
	CertificateStatusExpiring,
	CertificateStatusInvalid,
}

var certificateStrategies = []string{
	CertificateStrategyX509,
	CertificateStrategyKubeconfig,
}

var (
	defaultRecorderOnce sync.Once
	defaultRecorder     *Recorder
)

// Recorder owns the metrics that are set once at start-up.
type Recorder struct {
	buildInfo *prometheus.GaugeVec
}

func DefaultRecorder() *Recorder {
	defaultRecorderOnce.Do(func() {
		defaultRecorder = NewRecorder(ctrlmetrics.Registry)
	})

	return defaultRecorder
}

// RegisterBuildInfo registers kamaji_build_info once in the controller-runtime registry.
func RegisterBuildInfo() {
	DefaultRecorder()
}

func NewRecorder(registerer prometheus.Registerer) *Recorder {
	if registerer == nil {
		registerer = ctrlmetrics.Registry
	}

	recorder := &Recorder{
		buildInfo: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: kamajiNamespace,
			Subsystem: buildSubsystem,
			Name:      metricNameInfo,
			Help:      "Build information for Kamaji.",
		}, []string{labelVersion, labelCommit, labelDirty, labelRepo, labelBuildTime}),
	}

	registerer.MustRegister(recorder.buildInfo)

	recorder.buildInfo.WithLabelValues(
		kamajiversion.GitTag,
		kamajiversion.GitCommit,
		kamajiversion.GitDirty,
		kamajiversion.GitRepo,
		kamajiversion.BuildTime,
	).Set(1)

	return recorder
}

// NewCertificateStatusCounts returns a zeroed status by strategy matrix.
func NewCertificateStatusCounts() map[string]map[string]int {
	counts := make(map[string]map[string]int, len(certificateStatuses))

	for _, status := range certificateStatuses {
		counts[status] = make(map[string]int, len(certificateStrategies))

		for _, strategy := range certificateStrategies {
			counts[status][strategy] = 0
		}
	}

	return counts
}

func NormalizeTenantControlPlaneStatusLabel(status *kamajiv1alpha1.KubernetesVersionStatus) string {
	if status == nil {
		return string(kamajiv1alpha1.VersionUnknown)
	}

	if value := string(*status); slices.Contains(tenantControlPlaneStatuses, value) {
		return value
	}

	return string(kamajiv1alpha1.VersionUnknown)
}

func NormalizeDataStoreDriverLabel(driver kamajiv1alpha1.Driver) string {
	if slices.Contains(datastoreDrivers, string(driver)) {
		return string(driver)
	}

	return DataStoreDriverUnknown
}

func NormalizeDataStoreDriverStringLabel(driver string) string {
	return NormalizeDataStoreDriverLabel(kamajiv1alpha1.Driver(driver))
}

func NormalizeDataStoreConditionStatusLabel(status metav1.ConditionStatus) string {
	switch status {
	case metav1.ConditionTrue:
		return DataStoreStatusTrue
	case metav1.ConditionFalse:
		return DataStoreStatusFalse
	default:
		return DataStoreStatusUnknown
	}
}

func NormalizeTenantControlPlaneKubernetesVersionLabel(version string) string {
	if version == "" {
		return TenantControlPlaneKubernetesVersionUnknown
	}

	return version
}
