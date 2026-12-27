// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package datastore_test

import (
	"context"
	"errors"
	"fmt"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
	"github.com/clastix/kamaji/internal/resources/datastore"
)

var _ = Describe("DataStore multi-tenancy", func() {
	exclusive := kamajiv1alpha1.DataStoreSpec{Driver: kamajiv1alpha1.EtcdDriver, Exclusive: true}
	nats := kamajiv1alpha1.DataStoreSpec{Driver: kamajiv1alpha1.KineNatsDriver}
	claimOf := func(name string) *kamajiv1alpha1.DataStoreClaim {
		return &kamajiv1alpha1.DataStoreClaim{Namespace: "default", Name: name}
	}

	type option func(*kamajiv1alpha1.TenantControlPlane)

	stored := func(tcp *kamajiv1alpha1.TenantControlPlane) {
		tcp.Spec.DataStore = "ds-test"
		tcp.Status.Storage.DataStoreName = "ds-test"
	}
	override := func(tcp *kamajiv1alpha1.TenantControlPlane) {
		tcp.Spec.DataStoreOverrides = []kamajiv1alpha1.DataStoreOverride{{Resource: "/events", DataStore: "ds-test"}}
	}
	pending := func(tcp *kamajiv1alpha1.TenantControlPlane) {
		tcp.Spec.DataStore = "ds-test"
	}
	newTCP := func(name string, opt option) *kamajiv1alpha1.TenantControlPlane {
		tcp := &kamajiv1alpha1.TenantControlPlane{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: name}}
		opt(tcp)

		return tcp
	}

	newClient := func(funcs interceptor.Funcs, objects ...client.Object) client.Client {
		s := runtime.NewScheme()
		Expect(kamajiv1alpha1.AddToScheme(s)).To(Succeed())

		indexer := &kamajiv1alpha1.TenantControlPlaneStatusDataStore{}

		return fake.NewClientBuilder().
			WithScheme(s).
			WithObjects(objects...).
			WithStatusSubresource(&kamajiv1alpha1.DataStore{}).
			WithIndex(indexer.Object(), indexer.Field(), indexer.ExtractValue()).
			WithInterceptorFuncs(funcs).
			Build()
	}

	DescribeTable("CreateOrUpdate",
		func(spec kamajiv1alpha1.DataStoreSpec, claim *kamajiv1alpha1.DataStoreClaim, self option, others []option, wantErr string, wantClaim *kamajiv1alpha1.DataStoreClaim) {
			ds := &kamajiv1alpha1.DataStore{
				ObjectMeta: metav1.ObjectMeta{Name: "ds-test"},
				Spec:       spec,
				Status:     kamajiv1alpha1.DataStoreStatus{Ready: true, UsedBy: []string{"default/outdated"}, ClaimedBy: claim},
			}
			tcp := newTCP("tenant-a", self)
			objects := []client.Object{ds, tcp}

			for i, opt := range others {
				objects = append(objects, newTCP(fmt.Sprintf("tenant-%c", 'b'+i), opt))
			}

			cl := newClient(interceptor.Funcs{}, objects...)
			m := &datastore.MultiTenancy{Client: cl, APIReader: cl, DataStore: *ds}

			_, err := m.CreateOrUpdate(context.Background(), tcp)
			if wantErr == "" {
				Expect(err).NotTo(HaveOccurred())
			} else {
				Expect(err).To(MatchError(ContainSubstring(wantErr)))
			}

			var got kamajiv1alpha1.DataStore
			Expect(cl.Get(context.Background(), types.NamespacedName{Name: "ds-test"}, &got)).To(Succeed())
			Expect(got.Status.ClaimedBy).To(Equal(wantClaim))
			// The rest of the status belongs to the DataStore controller.
			Expect(got.Status.Ready).To(BeTrue())
			Expect(got.Status.UsedBy).To(Equal([]string{"default/outdated"}))
		},
		Entry("shared etcd is never claimed",
			kamajiv1alpha1.DataStoreSpec{Driver: kamajiv1alpha1.EtcdDriver}, nil, pending, []option{stored}, "", nil),
		Entry("exclusive etcd not used yet",
			exclusive, nil, pending, nil, "", claimOf("tenant-a")),
		Entry("exclusive etcd not used yet, as an override",
			exclusive, nil, override, nil, "", claimOf("tenant-a")),
		Entry("exclusive etcd claimed by the same tenant, with others referring to it",
			exclusive, claimOf("tenant-a"), stored, []option{pending, override}, "", claimOf("tenant-a")),
		Entry("exclusive etcd claimed by another tenant",
			exclusive, claimOf("tenant-b"), pending, nil, "exclusive and already in use", claimOf("tenant-b")),
		Entry("NATS claimed by another tenant",
			nats, claimOf("tenant-b"), pending, nil, "NATS doesn't support multi-tenancy", claimOf("tenant-b")),
		Entry("unclaimed, the only one storing its data takes it",
			exclusive, nil, stored, []option{pending, override}, "", claimOf("tenant-a")),
		Entry("unclaimed, another one is storing its data",
			exclusive, nil, pending, []option{stored}, "exclusive and already in use", nil),
		Entry("unclaimed, used as an override by another one",
			exclusive, nil, pending, []option{override}, "selected manually", nil),
		Entry("unclaimed, two of them are storing their data",
			exclusive, nil, stored, []option{stored}, "selected manually", nil),
	)

	It("does not claim the datastore upon a concurrent change", func() {
		ds := &kamajiv1alpha1.DataStore{ObjectMeta: metav1.ObjectMeta{Name: "ds-test"}, Spec: exclusive}
		tcp := newTCP("tenant-a", pending)
		raced := false
		cl := newClient(interceptor.Funcs{
			SubResourcePatch: func(ctx context.Context, c client.Client, subResource string, obj client.Object, patch client.Patch, opts ...client.SubResourcePatchOption) error {
				if !raced {
					raced = true

					var rival kamajiv1alpha1.DataStore
					Expect(c.Get(ctx, client.ObjectKeyFromObject(obj), &rival)).To(Succeed())
					rival.Status.ClaimedBy = claimOf("tenant-b")
					Expect(c.Status().Update(ctx, &rival)).To(Succeed())
				}

				return c.SubResource(subResource).Patch(ctx, obj, patch, opts...)
			},
		}, ds, tcp)
		m := &datastore.MultiTenancy{Client: cl, APIReader: cl, DataStore: *ds}

		_, err := m.CreateOrUpdate(context.Background(), tcp)
		Expect(apierrors.IsConflict(err)).To(BeTrue(), "got %v", err)

		var got kamajiv1alpha1.DataStore
		Expect(cl.Get(context.Background(), types.NamespacedName{Name: "ds-test"}, &got)).To(Succeed())
		Expect(got.Status.ClaimedBy).To(Equal(claimOf("tenant-b")))
	})

	It("fails when the ownership cannot be verified", func() {
		ds := &kamajiv1alpha1.DataStore{ObjectMeta: metav1.ObjectMeta{Name: "ds-test"}, Spec: exclusive}
		cl := newClient(interceptor.Funcs{
			Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
				return errors.New("apiserver unavailable")
			},
		}, ds)
		m := &datastore.MultiTenancy{Client: cl, APIReader: cl, DataStore: *ds}

		_, err := m.CreateOrUpdate(context.Background(), newTCP("tenant-a", pending))
		Expect(err).To(MatchError(ContainSubstring("apiserver unavailable")))
	})
})
