// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"testing"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
)

func TestResolveTenantControlPlaneAddressFromAssignedEndpoint(t *testing.T) {
	t.Parallel()

	tcp := &kamajiv1alpha1.TenantControlPlane{
		Status: kamajiv1alpha1.TenantControlPlaneStatus{
			ControlPlaneEndpoint: "203.0.113.10:6443",
		},
	}

	if address := resolveTenantControlPlaneAddress(tcp); address != "https://203.0.113.10:6443" {
		t.Fatalf("expected endpoint address https://203.0.113.10:6443, got %q", address)
	}
}

func TestResolveTenantControlPlaneAddressBracketsIPv6(t *testing.T) {
	t.Parallel()

	tcp := &kamajiv1alpha1.TenantControlPlane{
		Status: kamajiv1alpha1.TenantControlPlaneStatus{
			ControlPlaneEndpoint: "[2001:db8::1]:6443",
		},
	}

	if address := resolveTenantControlPlaneAddress(tcp); address != "https://[2001:db8::1]:6443" {
		t.Fatalf("expected bracketed IPv6 address, got %q", address)
	}
}

func TestResolveTenantControlPlaneAddressReturnsEmptyWhenUnresolvable(t *testing.T) {
	t.Parallel()

	tcp := &kamajiv1alpha1.TenantControlPlane{
		Spec: kamajiv1alpha1.TenantControlPlaneSpec{
			ControlPlane: kamajiv1alpha1.ControlPlane{
				Service: kamajiv1alpha1.ServiceSpec{ServiceType: kamajiv1alpha1.ServiceTypeLoadBalancer},
			},
		},
	}

	if address := resolveTenantControlPlaneAddress(tcp); address != "" {
		t.Fatalf("expected empty address fallback, got %q", address)
	}
}

func TestClassifyTenantControlPlaneExposureStrategyLabel(t *testing.T) {
	t.Parallel()

	service := &kamajiv1alpha1.TenantControlPlane{}
	service.Spec.ControlPlane.Service.ServiceType = kamajiv1alpha1.ServiceTypeClusterIP

	gateway := &kamajiv1alpha1.TenantControlPlane{}
	gateway.Spec.ControlPlane.Gateway = &kamajiv1alpha1.GatewaySpec{}

	cases := map[string]struct {
		tcp  *kamajiv1alpha1.TenantControlPlane
		want string
	}{
		"service": {tcp: service, want: TenantControlPlaneExposureService},
		"gateway": {tcp: gateway, want: TenantControlPlaneExposureGateway},
		"unknown": {tcp: &kamajiv1alpha1.TenantControlPlane{}, want: TenantControlPlaneExposureUnknown},
	}

	for name, tc := range cases {
		if got := classifyTenantControlPlaneExposureStrategyLabel(tc.tcp); got != tc.want {
			t.Fatalf("%s: expected %q, got %q", name, tc.want, got)
		}
	}
}
