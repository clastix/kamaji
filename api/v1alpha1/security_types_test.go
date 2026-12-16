// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

var _ = Describe("Security defaults", func() {
	It("defaults security.pki when security is omitted", func() {
		ctx := context.Background()

		// Built as unstructured since a typed client always sends the security struct.
		obj := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": GroupVersion.String(),
			"kind":       "TenantControlPlane",
			"metadata": map[string]any{
				"generateName": "tcp-security-",
				"namespace":    "default",
			},
			"spec": map[string]any{
				"controlPlane": map[string]any{
					"service": map[string]any{"serviceType": string(ServiceTypeClusterIP)},
				},
				"kubernetes": map[string]any{
					"version": "v1.36.3",
					"kubelet": map[string]any{"cgroupfs": "systemd"},
				},
			},
		}}
		Expect(k8sClient.Create(ctx, obj)).To(Succeed())
		DeferCleanup(func() {
			Expect(k8sClient.Delete(ctx, obj)).To(Succeed())
		})

		pki, found, err := unstructured.NestedMap(obj.Object, "spec", "security", "pki")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue(), "security.pki was not defaulted")
		Expect(pki).To(BeEmpty())
	})
})
