// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"net"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/api/meta"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
)

const httpsScheme = "https://"

func classifyTenantControlPlaneStatusLabel(tcp *kamajiv1alpha1.TenantControlPlane) string {
	return NormalizeTenantControlPlaneStatusLabel(tcp.Status.Kubernetes.Version.Status)
}

func classifyTenantControlPlaneReadyLabel(status string) string {
	if status == string(kamajiv1alpha1.VersionReady) {
		return ReadyLabelTrue
	}

	return ReadyLabelFalse
}

func classifyTenantControlPlaneExposureStrategyLabel(tcp *kamajiv1alpha1.TenantControlPlane) string {
	if tcp.Spec.ControlPlane.Gateway != nil {
		return TenantControlPlaneExposureGateway
	}

	if tcp.Spec.ControlPlane.Service.ServiceType != "" {
		return TenantControlPlaneExposureService
	}

	return TenantControlPlaneExposureUnknown
}

// resolveTenantControlPlaneAddress returns an empty string when no reachable address is assigned yet.
func resolveTenantControlPlaneAddress(tcp *kamajiv1alpha1.TenantControlPlane) string {
	address, port, err := tcp.AssignedControlPlaneAddress()
	if err != nil || strings.TrimSpace(address) == "" || port <= 0 {
		return ""
	}

	return formatHTTPSAddress(address, port)
}

func formatHTTPSAddress(host string, port int32) string {
	return httpsScheme + net.JoinHostPort(host, strconv.FormatInt(int64(port), 10))
}

func classifyDataStoreStatusLabel(ds *kamajiv1alpha1.DataStore) string {
	condition := meta.FindStatusCondition(ds.Status.Conditions, kamajiv1alpha1.DataStoreConditionValidType)
	if condition == nil {
		return DataStoreStatusUnknown
	}

	return NormalizeDataStoreConditionStatusLabel(condition.Status)
}

func classifyDataStoreReadyLabel(ds *kamajiv1alpha1.DataStore) string {
	if ds.Status.Ready {
		return ReadyLabelTrue
	}

	return ReadyLabelFalse
}
