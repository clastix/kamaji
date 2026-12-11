// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"github.com/prometheus/client_golang/prometheus"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
)

var (
	dataStoreInfoDesc = newDesc(datastoreSubsystem, metricNameInfo,
		"Identity and high-level configuration information for DataStore resources.",
		labelDataStoreName, labelDriver)
	dataStoreStatusDesc = newDesc(datastoreSubsystem, metricNameStatus,
		"Current status and readiness of DataStore resources.",
		labelDataStoreName, labelStatus, labelReady)
	dataStoresCurrentDesc = newDesc(datastoresSubsystem, metricNameCurrent,
		"Current number of DataStore resources by name, ready flag and driver.",
		labelDataStoreName, labelReady, labelDriver)
)

// DataStoreCollector computes the DataStore gauges at scrape time.
type DataStoreCollector struct {
	collectorBase
}

func NewDataStoreCollector(params CollectorParams) *DataStoreCollector {
	return &DataStoreCollector{collectorBase: newCollectorBase(params)}
}

func (c *DataStoreCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- dataStoreInfoDesc
	ch <- dataStoreStatusDesc
	ch <- dataStoresCurrentDesc
}

func (c *DataStoreCollector) Collect(ch chan<- prometheus.Metric) {
	if !c.isElected() {
		return
	}

	var dsList kamajiv1alpha1.DataStoreList
	if !c.listCached(&dsList) {
		return
	}

	for i := range dsList.Items {
		ds := &dsList.Items[i]
		driver := NormalizeDataStoreDriverLabel(ds.Spec.Driver)
		ready := classifyDataStoreReadyLabel(ds)

		ch <- gauge(dataStoreStatusDesc, 1, ds.GetName(), classifyDataStoreStatusLabel(ds), ready)
		ch <- gauge(dataStoreInfoDesc, 1, ds.GetName(), driver)

		for _, readyValue := range readyLabelValues {
			value := 0.0
			if readyValue == ready {
				value = 1
			}

			ch <- gauge(dataStoresCurrentDesc, value, ds.GetName(), readyValue, driver)
		}
	}
}
