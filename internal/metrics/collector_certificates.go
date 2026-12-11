// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
	k8stypes "k8s.io/apimachinery/pkg/types"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
)

var certificatesCurrentDesc = newDesc(certificatesSubsystem, metricNameCurrent,
	"Current number of certificate Secrets by tcp_namespace, tcp_name, status and strategy.",
	labelTCPNamespace, labelTCPName, labelStatus, labelStrategy)

// CertificateCollectorParams configures the certificate gauges.
type CertificateCollectorParams struct {
	CollectorParams

	Store *CertificateStore
	// Deadline is the expiration threshold a certificate is reported as expiring within.
	Deadline time.Duration
	// Now is overridable for tests.
	Now func() time.Time
}

// CertificateCollector reports the certificate Secrets observed by the CertificateLifecycle controller.
type CertificateCollector struct {
	collectorBase

	store    *CertificateStore
	deadline time.Duration
	now      func() time.Time
}

func NewCertificateCollector(params CertificateCollectorParams) *CertificateCollector {
	now := params.Now
	if now == nil {
		now = time.Now
	}

	return &CertificateCollector{
		collectorBase: newCollectorBase(params.CollectorParams),
		store:         params.Store,
		deadline:      params.Deadline,
		now:           now,
	}
}

func (c *CertificateCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- certificatesCurrentDesc
}

func (c *CertificateCollector) Collect(ch chan<- prometheus.Metric) {
	if !c.isElected() {
		return
	}

	counts := c.store.Counts(c.now().Add(c.deadline))
	// Every TenantControlPlane reports its gauges, zeroed when it has no certificate Secret yet.
	var tcpList kamajiv1alpha1.TenantControlPlaneList
	if c.listCached(&tcpList) {
		for i := range tcpList.Items {
			key := k8stypes.NamespacedName{Namespace: tcpList.Items[i].GetNamespace(), Name: tcpList.Items[i].GetName()}
			if _, ok := counts[key]; !ok {
				counts[key] = NewCertificateStatusCounts()
			}
		}
	}

	for tcp, tcpCounts := range counts {
		for _, status := range certificateStatuses {
			for _, strategy := range certificateStrategies {
				ch <- gauge(certificatesCurrentDesc, float64(tcpCounts[status][strategy]), tcp.Namespace, tcp.Name, status, strategy)
			}
		}
	}
}
