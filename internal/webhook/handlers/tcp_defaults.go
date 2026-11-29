// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package handlers

import (
	"context"
	"fmt"
	"net/netip"

	"gomodules.xyz/jsonpatch/v2"
	"k8s.io/apimachinery/pkg/runtime"
	pointer "k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
	"github.com/clastix/kamaji/internal/webhook/utils"
)

type TenantControlPlaneDefaults struct {
	DefaultDatastore string
}

func (t TenantControlPlaneDefaults) OnCreate(object runtime.Object) AdmissionResponse {
	return func(context.Context, admission.Request) ([]jsonpatch.JsonPatchOperation, error) {
		original := object.(*kamajiv1alpha1.TenantControlPlane) //nolint:forcetypeassert

		defaulted := original.DeepCopy()
		t.defaultUnsetFields(defaulted)

		if len(defaulted.Spec.NetworkProfile.DNSServiceIPs) == 0 {
			var cidrs []string

			if len(defaulted.Spec.NetworkProfile.ServiceCIDRs) > 0 {
				cidrs = defaulted.Spec.NetworkProfile.ServiceCIDRs
			} else if defaulted.Spec.NetworkProfile.ServiceCIDR != "" { //nolint:staticcheck // intentional read of deprecated field
				// Backward compatibility
				cidrs = []string{defaulted.Spec.NetworkProfile.ServiceCIDR} //nolint:staticcheck // intentional read of deprecated field
			}

			dnsIPs := make([]string, 0, len(cidrs))

			for _, cidr := range cidrs {
				ip, err := defaultDNSServiceIP(cidr)
				if err != nil {
					return nil, fmt.Errorf("cannot define resulting DNS Service IP: %w", err)
				}

				dnsIPs = append(dnsIPs, ip)
			}

			defaulted.Spec.NetworkProfile.DNSServiceIPs = dnsIPs
		}

		operations, err := utils.JSONPatch(original, defaulted)
		if err != nil {
			return nil, fmt.Errorf("cannot create patch responses upon Tenant Control Plane creation: %w", err)
		}

		return operations, nil
	}
}

func (t TenantControlPlaneDefaults) OnDelete(runtime.Object) AdmissionResponse {
	return utils.NilOp()
}

func (t TenantControlPlaneDefaults) OnUpdate(runtime.Object, runtime.Object) AdmissionResponse {
	// all immutability requirements are handled trough CEL annotations on the TenantControlPlaneSpec type
	return utils.NilOp()
}

func (t TenantControlPlaneDefaults) defaultUnsetFields(tcp *kamajiv1alpha1.TenantControlPlane) {
	if len(tcp.Spec.DataStore) == 0 && t.DefaultDatastore != "" {
		tcp.Spec.DataStore = t.DefaultDatastore
	}

	if tcp.Spec.ControlPlane.Deployment.Replicas == nil {
		tcp.Spec.ControlPlane.Deployment.Replicas = pointer.To(int32(2))
	}

	if len(tcp.Spec.DataStoreSchema) == 0 {
		tcp.Spec.DataStoreSchema = tcp.GetDefaultDatastoreSchema()
	}

	if len(tcp.Spec.DataStoreUsername) == 0 {
		tcp.Spec.DataStoreUsername = tcp.GetDefaultDatastoreUsername()
	}

	// Backward compatibility for serviceCidr and podCidr fields
	if len(tcp.Spec.NetworkProfile.ServiceCIDRs) == 0 && tcp.Spec.NetworkProfile.ServiceCIDR != "" { //nolint:staticcheck // intentional read of deprecated field
		tcp.Spec.NetworkProfile.ServiceCIDRs = []string{tcp.Spec.NetworkProfile.ServiceCIDR} //nolint:staticcheck // intentional read of deprecated field
	}

	if len(tcp.Spec.NetworkProfile.PodCIDRs) == 0 && tcp.Spec.NetworkProfile.PodCIDR != "" { //nolint:staticcheck // intentional read of deprecated field
		tcp.Spec.NetworkProfile.PodCIDRs = []string{tcp.Spec.NetworkProfile.PodCIDR} //nolint:staticcheck // intentional read of deprecated field
	}
}

// defaultDNSServiceIP returns the 10th address of the service subnet, matching
// kubeadm's DNS IP convention for both families: 10.96.0.0/16 -> 10.96.0.10 and
// fd00::/120 -> fd00::a. Using a different offset for IPv6 would make the
// kubelet's cluster DNS disagree with the CoreDNS Service ClusterIP.
//
// The address is counted from the network address of the CIDR, not from the
// address as written, and a subnet too small to hold it is an error instead of
// a wrapped last byte.
func defaultDNSServiceIP(cidr string) (string, error) {
	prefix, err := netip.ParsePrefix(cidr)
	if err != nil {
		return "", err
	}

	prefix = prefix.Masked()

	ip := prefix.Addr()
	for range 10 {
		ip = ip.Next()
	}

	if !ip.IsValid() || !prefix.Contains(ip) {
		return "", fmt.Errorf("service CIDR %s is too small to hold the default DNS Service IP, set dnsServiceIPs explicitly", cidr)
	}

	return ip.String(), nil
}
