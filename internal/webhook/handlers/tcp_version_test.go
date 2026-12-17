// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package handlers_test

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
	"github.com/clastix/kamaji/internal/webhook/handlers"
)

var _ = Describe("TCP Kubernetes version webhook", func() {
	update := func(from, to string) error {
		tcp := func(version string) *kamajiv1alpha1.TenantControlPlane {
			return &kamajiv1alpha1.TenantControlPlane{
				ObjectMeta: metav1.ObjectMeta{Name: "test-tcp", Namespace: "default"},
				Spec:       kamajiv1alpha1.TenantControlPlaneSpec{Kubernetes: kamajiv1alpha1.KubernetesSpec{Version: version}},
			}
		}

		_, err := handlers.TenantControlPlaneVersion{}.OnUpdate(tcp(to), tcp(from))(context.Background(), admission.Request{})

		return err
	}

	DescribeTable("should allow upgrading",
		func(from, to string) {
			Expect(update(from, to)).To(Succeed())
		},
		Entry("to the next minor version", "v1.30.2", "v1.31.0"),
		Entry("to a newer patch version", "v1.30.0", "v1.30.5"),
	)

	It("should deny skipping a minor version", func() {
		Expect(update("v1.30.0", "v1.32.0")).To(MatchError(ContainSubstring("non-sequential")))
	})
})
