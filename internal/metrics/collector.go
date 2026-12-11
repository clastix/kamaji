// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"github.com/go-logr/logr"
	"github.com/prometheus/client_golang/prometheus"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// CollectorParams holds what the scrape-time collectors share.
type CollectorParams struct {
	// Reader must be backed by the informer cache: objects are listed without deep copies.
	Reader client.Reader
	// Elected gates the emission to the leader replica, since only the leader reconciles.
	Elected <-chan struct{}
	Logger  logr.Logger
}

type collectorBase struct {
	reader  client.Reader
	elected <-chan struct{}
	logger  logr.Logger
}

func newCollectorBase(params CollectorParams) collectorBase {
	return collectorBase{
		reader:  params.Reader,
		elected: params.Elected,
		logger:  params.Logger,
	}
}

func (c collectorBase) isElected() bool {
	if c.elected == nil {
		return true
	}

	select {
	case <-c.elected:
		return true
	default:
		return false
	}
}

func newDesc(subsystem, name, help string, labels ...string) *prometheus.Desc {
	return prometheus.NewDesc(prometheus.BuildFQName(kamajiNamespace, subsystem, name), help, labels, nil)
}

func gauge(desc *prometheus.Desc, value float64, labels ...string) prometheus.Metric {
	return prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, value, labels...)
}

// listCached lists from the cache without deep copies: the returned objects are shared and must not be mutated.
func (c collectorBase) listCached(list client.ObjectList) bool {
	ctx, cancel := NewRefreshContext()
	defer cancel()

	if err := c.reader.List(ctx, list, client.UnsafeDisableDeepCopy); err != nil {
		c.logger.Error(err, "cannot list objects for metrics collection")

		return false
	}

	return true
}
