// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package konnectivity

import (
	"reflect"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
)

// TestAgentSecurityContext asserts the declared SecurityContext reaches the agent
// container, and that it's cleared once removed from the TenantControlPlane.
func TestAgentSecurityContext(t *testing.T) {
	ds, deploy := &appsv1.DaemonSet{}, &appsv1.Deployment{}

	for mode, r := range map[kamajiv1alpha1.KonnectivityAgentMode]*Agent{
		kamajiv1alpha1.KonnectivityAgentModeDaemonSet:  {resource: ds},
		kamajiv1alpha1.KonnectivityAgentModeDeployment: {resource: deploy},
	} {
		t.Run(string(mode), func(t *testing.T) {
			tcp := agentTCP(nil)
			tcp.Spec.Addons.Konnectivity.KonnectivityAgentSpec.Mode = mode

			for _, want := range []*corev1.SecurityContext{nil, {RunAsNonRoot: new(true)}, nil} {
				tcp.Spec.Addons.Konnectivity.KonnectivityAgentSpec.SecurityContext = want

				if err := r.mutate(t.Context(), tcp)(); err != nil {
					t.Fatalf("mutate: %v", err)
				}

				template := ds.Spec.Template
				if mode == kamajiv1alpha1.KonnectivityAgentModeDeployment {
					template = deploy.Spec.Template
				}

				if got := template.Spec.Containers[0].SecurityContext; !reflect.DeepEqual(got, want) {
					t.Errorf("security context = %v, want %v", got, want)
				}
			}
		})
	}
}
