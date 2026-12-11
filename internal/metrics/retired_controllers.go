// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"sync"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

// controllerLabel is the label controller-runtime puts on its controller and workqueue metrics.
const controllerLabel = "controller"

// RetiredControllers tracks the names of stopped controllers whose series must no longer be exported.
// controller-runtime never deletes its per-controller series, so they are filtered when gathered.
type RetiredControllers struct {
	mu    sync.RWMutex
	names map[string]struct{}
}

func NewRetiredControllers() *RetiredControllers {
	return &RetiredControllers{names: map[string]struct{}{}}
}

func (r *RetiredControllers) Retire(names ...string) {
	if r == nil {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	for _, name := range names {
		r.names[name] = struct{}{}
	}
}

func (r *RetiredControllers) Revive(names ...string) {
	if r == nil {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	for _, name := range names {
		delete(r.names, name)
	}
}

func (r *RetiredControllers) snapshot() map[string]struct{} {
	if r == nil {
		return nil
	}

	r.mu.RLock()
	defer r.mu.RUnlock()

	if len(r.names) == 0 {
		return nil
	}

	names := make(map[string]struct{}, len(r.names))
	for name := range r.names {
		names[name] = struct{}{}
	}

	return names
}

// FilteringRegistry delegates to a registry and drops the series of retired controllers when gathering.
type FilteringRegistry struct {
	prometheus.Registerer

	gatherer prometheus.Gatherer
	retired  *RetiredControllers
}

// RegistererGatherer matches the controller-runtime metrics registry interface.
type RegistererGatherer interface {
	prometheus.Registerer
	prometheus.Gatherer
}

func NewFilteringRegistry(inner RegistererGatherer, retired *RetiredControllers) *FilteringRegistry {
	return &FilteringRegistry{
		Registerer: inner,
		gatherer:   inner,
		retired:    retired,
	}
}

func (f *FilteringRegistry) Gather() ([]*dto.MetricFamily, error) {
	families, err := f.gatherer.Gather()

	retired := f.retired.snapshot()
	if len(retired) == 0 {
		return families, err
	}

	// Filtering in place is safe only because prometheus.Registry builds fresh families on every Gather.
	filtered := families[:0]

	for _, family := range families {
		metrics := family.GetMetric()[:0]

		for _, metric := range family.GetMetric() {
			if !isRetired(metric, retired) {
				metrics = append(metrics, metric)
			}
		}

		if len(metrics) == 0 {
			continue
		}

		family.Metric = metrics
		filtered = append(filtered, family)
	}

	return filtered, err
}

func isRetired(metric *dto.Metric, retired map[string]struct{}) bool {
	for _, label := range metric.GetLabel() {
		if label.GetName() != controllerLabel {
			continue
		}

		_, ok := retired[label.GetValue()]

		return ok
	}

	return false
}
