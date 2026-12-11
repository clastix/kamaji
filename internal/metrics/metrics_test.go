// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	io_prometheus_client "github.com/prometheus/client_model/go"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
)

func TestNewRecorderRegistersOnlyBuildInfo(t *testing.T) {
	t.Parallel()

	registry := prometheus.NewRegistry()
	NewRecorder(registry)

	families, err := registry.Gather()
	if err != nil {
		t.Fatalf("failed to gather metrics: %v", err)
	}

	if len(families) != 1 || families[0].GetName() != "kamaji_build_info" {
		t.Fatalf("expected only kamaji_build_info, got %v", familyNames(families))
	}

	if got := families[0].GetMetric(); len(got) != 1 || got[0].GetGauge().GetValue() != 1 {
		t.Fatalf("expected a single build info sample set to 1, got %v", got)
	}
}

func TestNewCertificateStatusCountsIsZeroed(t *testing.T) {
	t.Parallel()

	counts := NewCertificateStatusCounts()
	if len(counts) != len(certificateStatuses) {
		t.Fatalf("expected %d statuses, got %d", len(certificateStatuses), len(counts))
	}

	for _, status := range certificateStatuses {
		for _, strategy := range certificateStrategies {
			if value, ok := counts[status][strategy]; !ok || value != 0 {
				t.Fatalf("expected %s/%s to be zero, got %v (present: %t)", status, strategy, value, ok)
			}
		}
	}
}

func TestNormalizeLabels(t *testing.T) {
	t.Parallel()

	unexpected := kamajiv1alpha1.KubernetesVersionStatus("Exploding")
	ready := kamajiv1alpha1.VersionReady

	if got := NormalizeTenantControlPlaneStatusLabel(nil); got != string(kamajiv1alpha1.VersionUnknown) {
		t.Fatalf("expected Unknown for nil status, got %q", got)
	}
	if got := NormalizeTenantControlPlaneStatusLabel(&unexpected); got != string(kamajiv1alpha1.VersionUnknown) {
		t.Fatalf("expected Unknown for unexpected status, got %q", got)
	}
	if got := NormalizeTenantControlPlaneStatusLabel(&ready); got != string(kamajiv1alpha1.VersionReady) {
		t.Fatalf("expected Ready, got %q", got)
	}
	if got := NormalizeDataStoreDriverLabel("unsupported"); got != DataStoreDriverUnknown {
		t.Fatalf("expected unknown driver, got %q", got)
	}
	if got := NormalizeTenantControlPlaneKubernetesVersionLabel(""); got != TenantControlPlaneKubernetesVersionUnknown {
		t.Fatalf("expected unknown version, got %q", got)
	}
}

func familyNames(families []*io_prometheus_client.MetricFamily) []string {
	names := make([]string, 0, len(families))
	for _, family := range families {
		names = append(names, family.GetName())
	}

	return names
}
