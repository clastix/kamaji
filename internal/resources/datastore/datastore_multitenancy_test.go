// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package datastore_test

import (
	"context"
	"errors"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
	"github.com/clastix/kamaji/internal/resources/datastore"
)

var _ = Describe("DataStore multi-tenancy", func() {
	tcp := &kamajiv1alpha1.TenantControlPlane{
		ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "tenant-a"},
	}

	newClient := func(ds *kamajiv1alpha1.DataStore, funcs ...interceptor.Funcs) client.Client {
		s := runtime.NewScheme()
		Expect(kamajiv1alpha1.AddToScheme(s)).To(Succeed())

		builder := fake.NewClientBuilder().WithScheme(s).WithObjects(ds)
		if len(funcs) > 0 {
			builder = builder.WithInterceptorFuncs(funcs[0])
		}

		return builder.Build()
	}

	DescribeTable("CreateOrUpdate",
		func(spec kamajiv1alpha1.DataStoreSpec, usedBy []string, wantErr string) {
			ds := &kamajiv1alpha1.DataStore{
				ObjectMeta: metav1.ObjectMeta{Name: "ds-test"},
				Spec:       spec,
				Status:     kamajiv1alpha1.DataStoreStatus{UsedBy: usedBy},
			}
			cl := newClient(ds)

			m := &datastore.MultiTenancy{
				Client:    cl,
				DataStore: *ds,
			}

			_, err := m.CreateOrUpdate(context.Background(), tcp)
			if wantErr == "" {
				Expect(err).NotTo(HaveOccurred())
			} else {
				Expect(err).To(MatchError(ContainSubstring(wantErr)))
			}
		},
		Entry("shared etcd used by another tenant",
			kamajiv1alpha1.DataStoreSpec{Driver: kamajiv1alpha1.EtcdDriver}, []string{"default/tenant-b"}, ""),
		Entry("exclusive etcd not used yet",
			kamajiv1alpha1.DataStoreSpec{Driver: kamajiv1alpha1.EtcdDriver, Exclusive: true}, nil, ""),
		Entry("exclusive etcd already used by the same tenant",
			kamajiv1alpha1.DataStoreSpec{Driver: kamajiv1alpha1.EtcdDriver, Exclusive: true}, []string{"default/tenant-a"}, ""),
		Entry("exclusive etcd used by another tenant",
			kamajiv1alpha1.DataStoreSpec{Driver: kamajiv1alpha1.EtcdDriver, Exclusive: true}, []string{"default/tenant-b"}, "exclusive and already in use"),
		Entry("NATS used by another tenant",
			kamajiv1alpha1.DataStoreSpec{Driver: kamajiv1alpha1.KineNatsDriver}, []string{"default/tenant-b"}, "NATS doesn't support multi-tenancy"),
		Entry("exclusive etcd used by multiple tenants including self",
			kamajiv1alpha1.DataStoreSpec{Driver: kamajiv1alpha1.EtcdDriver, Exclusive: true}, []string{"default/tenant-a", "default/tenant-b"}, "exclusive and already in use"),
		Entry("NATS used by multiple tenants including self",
			kamajiv1alpha1.DataStoreSpec{Driver: kamajiv1alpha1.KineNatsDriver}, []string{"default/tenant-a", "default/tenant-b"}, "NATS doesn't support multi-tenancy"),
	)

	It("atomically claims an exclusive datastore and rejects a second tenant before status.usedBy is populated", func() {
		ds := &kamajiv1alpha1.DataStore{
			ObjectMeta: metav1.ObjectMeta{Name: "exclusive-ds"},
			Spec:       kamajiv1alpha1.DataStoreSpec{Driver: kamajiv1alpha1.EtcdDriver, Exclusive: true},
		}
		cl := newClient(ds)

		tcpB := &kamajiv1alpha1.TenantControlPlane{
			ObjectMeta: metav1.ObjectMeta{Namespace: "other", Name: "tenant-b"},
		}

		m := &datastore.MultiTenancy{Client: cl, DataStore: *ds}

		_, err := m.CreateOrUpdate(context.Background(), tcp)
		Expect(err).NotTo(HaveOccurred())

		var got kamajiv1alpha1.DataStore
		Expect(cl.Get(context.Background(), types.NamespacedName{Name: "exclusive-ds"}, &got)).To(Succeed())
		Expect(got.Annotations[kamajiv1alpha1.DataStoreOwnerAnnotation]).To(Equal("default/tenant-a"))

		// Re-running for the same tenant succeeds.
		_, err = m.CreateOrUpdate(context.Background(), tcp)
		Expect(err).NotTo(HaveOccurred())

		// A second tenant is refused even though status.usedBy is still empty.
		_, err = m.CreateOrUpdate(context.Background(), tcpB)
		Expect(err).To(MatchError(ContainSubstring("exclusive and already in use")))
	})

	It("fails closed when the optimistic-concurrency claim conflicts or errors", func() {
		ds := &kamajiv1alpha1.DataStore{
			ObjectMeta: metav1.ObjectMeta{Name: "exclusive-race"},
			Spec:       kamajiv1alpha1.DataStoreSpec{Driver: kamajiv1alpha1.EtcdDriver, Exclusive: true},
		}
		cl := newClient(ds, interceptor.Funcs{
			Update: func(context.Context, client.WithWatch, client.Object, ...client.UpdateOption) error {
				return apierrors.NewConflict(schema.GroupResource{Group: "kamaji.clastix.io", Resource: "datastores"}, "exclusive-race", errors.New("concurrent update"))
			},
		})

		m := &datastore.MultiTenancy{Client: cl, DataStore: *ds}

		_, err := m.CreateOrUpdate(context.Background(), tcp)
		Expect(err).To(HaveOccurred())
		Expect(apierrors.IsConflict(err)).To(BeTrue())
	})

	It("fails closed when the client is nil or Get fails", func() {
		ds := &kamajiv1alpha1.DataStore{
			ObjectMeta: metav1.ObjectMeta{Name: "exclusive-err"},
			Spec:       kamajiv1alpha1.DataStoreSpec{Driver: kamajiv1alpha1.EtcdDriver, Exclusive: true},
		}

		mNil := &datastore.MultiTenancy{DataStore: *ds}
		_, err := mNil.CreateOrUpdate(context.Background(), tcp)
		Expect(err).To(HaveOccurred())

		cl := newClient(ds, interceptor.Funcs{
			Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
				return errors.New("apiserver unavailable")
			},
		})
		mErr := &datastore.MultiTenancy{Client: cl, DataStore: *ds}
		_, err = mErr.CreateOrUpdate(context.Background(), tcp)
		Expect(err).To(MatchError(ContainSubstring("apiserver unavailable")))
	})

	It("does not annotate shared datastores", func() {
		ds := &kamajiv1alpha1.DataStore{
			ObjectMeta: metav1.ObjectMeta{Name: "shared-ds"},
			Spec:       kamajiv1alpha1.DataStoreSpec{Driver: kamajiv1alpha1.EtcdDriver},
		}
		cl := newClient(ds)

		m := &datastore.MultiTenancy{Client: cl, DataStore: *ds}
		_, err := m.CreateOrUpdate(context.Background(), tcp)
		Expect(err).NotTo(HaveOccurred())

		var got kamajiv1alpha1.DataStore
		Expect(cl.Get(context.Background(), types.NamespacedName{Name: "shared-ds"}, &got)).To(Succeed())
		Expect(got.Annotations).NotTo(HaveKey(kamajiv1alpha1.DataStoreOwnerAnnotation))
	})
})
