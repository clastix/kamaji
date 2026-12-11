// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"slices"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

func TestFilteringRegistryHidesRetiredControllers(t *testing.T) {
	t.Parallel()

	reconciles := prometheus.NewCounterVec(prometheus.CounterOpts{Name: "test_reconcile_total", Help: "test"}, []string{controllerLabel})
	unrelated := prometheus.NewGauge(prometheus.GaugeOpts{Name: "test_unrelated", Help: "test"})

	retired := NewRetiredControllers()
	registry := NewFilteringRegistry(prometheus.NewRegistry(), retired)
	registry.MustRegister(reconciles, unrelated)

	reconciles.WithLabelValues("default-tcp-a-coredns").Inc()
	reconciles.WithLabelValues("default-tcp-b-coredns").Inc()
	unrelated.Set(1)

	assertControllers(t, registry, "default-tcp-a-coredns", "default-tcp-b-coredns")

	retired.Retire("default-tcp-a-coredns")
	assertControllers(t, registry, "default-tcp-b-coredns")
	assertFamilyPresent(t, registry, "test_unrelated", true)

	retired.Retire("default-tcp-b-coredns")
	assertFamilyPresent(t, registry, "test_reconcile_total", false)
	assertFamilyPresent(t, registry, "test_unrelated", true)

	retired.Revive("default-tcp-a-coredns", "default-tcp-b-coredns")
	assertControllers(t, registry, "default-tcp-a-coredns", "default-tcp-b-coredns")
}

func TestFilteringRegistryWithoutRetiredSet(t *testing.T) {
	t.Parallel()

	reconciles := prometheus.NewCounterVec(prometheus.CounterOpts{Name: "test_reconcile_total", Help: "test"}, []string{controllerLabel})

	registry := NewFilteringRegistry(prometheus.NewRegistry(), nil)
	registry.MustRegister(reconciles)
	reconciles.WithLabelValues("secret").Inc()

	assertControllers(t, registry, "secret")
}

func assertControllers(t *testing.T, gatherer prometheus.Gatherer, want ...string) {
	t.Helper()

	families, err := gatherer.Gather()
	if err != nil {
		t.Fatalf("failed to gather metrics: %v", err)
	}

	var got []string

	for _, family := range families {
		if family.GetName() != "test_reconcile_total" {
			continue
		}

		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				if label.GetName() == controllerLabel {
					got = append(got, label.GetValue())
				}
			}
		}
	}

	slices.Sort(got)
	slices.Sort(want)

	if !slices.Equal(got, want) {
		t.Fatalf("expected controllers %v, got %v", want, got)
	}
}

func assertFamilyPresent(t *testing.T, gatherer prometheus.Gatherer, name string, want bool) {
	t.Helper()

	families, err := gatherer.Gather()
	if err != nil {
		t.Fatalf("failed to gather metrics: %v", err)
	}

	got := slices.ContainsFunc(families, func(family *dto.MetricFamily) bool { return family.GetName() == name })
	if got != want {
		t.Fatalf("expected family %s present=%t, got %t", name, want, got)
	}
}
