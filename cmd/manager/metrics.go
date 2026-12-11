// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package manager

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
	ctrl "sigs.k8s.io/controller-runtime"
	ctrlmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"

	"github.com/clastix/kamaji/internal/metrics"
)

const metricsLoggerName = "metrics"

type setupMetricsParams struct {
	CertificateStore    *metrics.CertificateStore
	RetiredControllers  *metrics.RetiredControllers
	CertificateDeadline time.Duration
}

// setupMetrics registers the scrape-time collectors and hides the series of stopped soot controllers.
func setupMetrics(mgr ctrl.Manager, params setupMetricsParams) error {
	// The metrics server reads the registry when it starts, so the wrapper is in place before mgr.Start.
	ctrlmetrics.Registry = metrics.NewFilteringRegistry(ctrlmetrics.Registry, params.RetiredControllers)

	metrics.RegisterBuildInfo()

	collectorParams := metrics.CollectorParams{
		Reader:  mgr.GetClient(),
		Elected: mgr.Elected(),
		Logger:  ctrl.Log.WithName(metricsLoggerName),
	}

	collectors := []prometheus.Collector{
		metrics.NewTenantControlPlaneCollector(collectorParams),
		metrics.NewDataStoreCollector(collectorParams),
		metrics.NewCertificateCollector(metrics.CertificateCollectorParams{
			CollectorParams: collectorParams,
			Store:           params.CertificateStore,
			Deadline:        params.CertificateDeadline,
		}),
	}

	for _, collector := range collectors {
		if err := ctrlmetrics.Registry.Register(collector); err != nil {
			return err
		}
	}

	return nil
}
