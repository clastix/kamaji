// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"github.com/prometheus/client_golang/prometheus"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
)

var (
	tenantControlPlaneInfoDesc = newDesc(tenantControlPlaneSubsystem, metricNameInfo,
		"Identity and high-level configuration information for TenantControlPlane resources.",
		labelTCPNamespace, labelTCPName, labelKubernetesVer, labelDatastoreDriver, labelAddress, labelExposureStrategy)
	tenantControlPlaneStatusDesc = newDesc(tenantControlPlaneSubsystem, metricNameStatus,
		"Current status and readiness of TenantControlPlane resources.",
		labelTCPNamespace, labelTCPName, labelStatus, labelReady)
	tenantControlPlanesCurrentDesc = newDesc(tenantControlPlanesS, metricNameCurrent,
		"Current number of TenantControlPlane resources by ready flag.",
		labelReady)
)

// TenantControlPlaneCollector computes the TenantControlPlane gauges at scrape time.
type TenantControlPlaneCollector struct {
	collectorBase
}

func NewTenantControlPlaneCollector(params CollectorParams) *TenantControlPlaneCollector {
	return &TenantControlPlaneCollector{collectorBase: newCollectorBase(params)}
}

func (c *TenantControlPlaneCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- tenantControlPlaneInfoDesc
	ch <- tenantControlPlaneStatusDesc
	ch <- tenantControlPlanesCurrentDesc
}

func (c *TenantControlPlaneCollector) Collect(ch chan<- prometheus.Metric) {
	if !c.isElected() {
		return
	}

	var tcpList kamajiv1alpha1.TenantControlPlaneList
	if !c.listCached(&tcpList) {
		return
	}

	counts := map[string]int{ReadyLabelTrue: 0, ReadyLabelFalse: 0}

	for i := range tcpList.Items {
		tcp := &tcpList.Items[i]
		status := classifyTenantControlPlaneStatusLabel(tcp)
		ready := classifyTenantControlPlaneReadyLabel(status)
		counts[ready]++

		ch <- gauge(tenantControlPlaneStatusDesc, 1, tcp.GetNamespace(), tcp.GetName(), status, ready)
		ch <- gauge(tenantControlPlaneInfoDesc, 1,
			tcp.GetNamespace(),
			tcp.GetName(),
			NormalizeTenantControlPlaneKubernetesVersionLabel(tcp.Spec.Kubernetes.Version),
			NormalizeDataStoreDriverStringLabel(tcp.Status.Storage.Driver),
			resolveTenantControlPlaneAddress(tcp),
			classifyTenantControlPlaneExposureStrategyLabel(tcp),
		)
	}

	for _, ready := range readyLabelValues {
		ch <- gauge(tenantControlPlanesCurrentDesc, float64(counts[ready]), ready)
	}
}
