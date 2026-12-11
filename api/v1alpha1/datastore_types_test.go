// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var _ = Describe("DataStore endpoints validation", func() {
	var (
		ctx context.Context
		ds  *DataStore
	)

	BeforeEach(func() {
		ctx = context.Background()
		ds = &DataStore{
			ObjectMeta: metav1.ObjectMeta{GenerateName: "ds-endpoints-"},
			Spec: DataStoreSpec{
				Driver: KinePostgreSQLDriver,
				// basicAuth with inline content satisfies the non-etcd auth CEL rules.
				BasicAuth: &BasicAuth{
					Username: ContentRef{Content: []byte("user")},
					Password: ContentRef{Content: []byte("pass")},
				},
			},
		}
	})

	AfterEach(func() {
		if ds.GetName() != "" {
			if err := k8sClient.Delete(ctx, ds); err != nil && !apierrors.IsNotFound(err) {
				Expect(err).NotTo(HaveOccurred())
			}
		}
	})

	It("accepts an IPv4 host:port endpoint", func() {
		ds.Spec.Endpoints = Endpoints{"10.0.0.1:2379"}
		Expect(k8sClient.Create(ctx, ds)).To(Succeed())
	})

	It("accepts an FQDN host:port endpoint", func() {
		ds.Spec.Endpoints = Endpoints{"postgresql.example.com:5432"}
		Expect(k8sClient.Create(ctx, ds)).To(Succeed())
	})

	It("accepts a bracketed IPv6 host:port endpoint", func() {
		ds.Spec.Endpoints = Endpoints{"[2001:db8::1]:2379"}
		Expect(k8sClient.Create(ctx, ds)).To(Succeed())
	})

	It("denies a bare (unbracketed) IPv6 endpoint", func() {
		ds.Spec.Endpoints = Endpoints{"2001:db8::1:2379"}

		err := k8sClient.Create(ctx, ds)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("an IPv6 endpoint address must be bracketed"))
	})

	It("keeps the migration Job scheduling constraints and security contexts", func() {
		migration := &DataStoreMigration{
			NodeSelector: map[string]string{"node-role.kubernetes.io/control-plane": ""},
			Tolerations: []corev1.Toleration{{
				Key:      "node-role.kubernetes.io/control-plane",
				Operator: corev1.TolerationOpExists,
				Effect:   corev1.TaintEffectNoSchedule,
			}},
			Affinity: &corev1.Affinity{
				NodeAffinity: &corev1.NodeAffinity{
					RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{
						NodeSelectorTerms: []corev1.NodeSelectorTerm{{
							MatchExpressions: []corev1.NodeSelectorRequirement{{
								Key:      "kubernetes.io/arch",
								Operator: corev1.NodeSelectorOpIn,
								Values:   []string{"amd64"},
							}},
						}},
					},
				},
			},
			PodSecurityContext: &corev1.PodSecurityContext{
				RunAsNonRoot:   new(true),
				RunAsUser:      new(int64(1000)),
				SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
			},
			SecurityContext: &corev1.SecurityContext{
				AllowPrivilegeEscalation: new(false),
				ReadOnlyRootFilesystem:   new(true),
				Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
			},
		}

		ds.Spec.Endpoints = Endpoints{"10.0.0.1:2379"}
		ds.Spec.Migration = migration
		Expect(k8sClient.Create(ctx, ds)).To(Succeed())

		var got DataStore
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ds), &got)).To(Succeed())
		Expect(got.Spec.Migration).To(Equal(migration))
	})
})

var _ = Describe("DataStore exclusive validation", func() {
	var (
		ctx context.Context
		ds  *DataStore
	)

	BeforeEach(func() {
		ctx = context.Background()
		ds = &DataStore{
			ObjectMeta: metav1.ObjectMeta{GenerateName: "ds-exclusive-"},
			Spec: DataStoreSpec{
				Driver:    EtcdDriver,
				Endpoints: Endpoints{"etcd-0:2379"},
				TLSConfig: &TLSConfig{
					CertificateAuthority: CertKeyPair{
						Certificate: ContentRef{Content: []byte("ca")},
						PrivateKey:  &ContentRef{Content: []byte("ca-key")},
					},
					ClientCertificate: &ClientCertificate{
						Certificate: ContentRef{Content: []byte("cert")},
						PrivateKey:  ContentRef{Content: []byte("key")},
					},
				},
			},
		}
	})

	AfterEach(func() {
		if ds.GetName() != "" {
			if err := k8sClient.Delete(ctx, ds); err != nil && !apierrors.IsNotFound(err) {
				Expect(err).NotTo(HaveOccurred())
			}
		}
	})

	It("accepts an exclusive etcd DataStore", func() {
		ds.Spec.Exclusive = true
		Expect(k8sClient.Create(ctx, ds)).To(Succeed())
	})

	It("denies an exclusive DataStore with a driver other than etcd", func() {
		ds.Spec = DataStoreSpec{
			Driver:    KinePostgreSQLDriver,
			Endpoints: Endpoints{"postgresql:5432"},
			BasicAuth: &BasicAuth{
				Username: ContentRef{Content: []byte("user")},
				Password: ContentRef{Content: []byte("pass")},
			},
			Exclusive: true,
		}

		err := k8sClient.Create(ctx, ds)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("exclusive is supported only with the etcd driver"))
	})

	It("denies making a shared DataStore exclusive", func() {
		Expect(k8sClient.Create(ctx, ds)).To(Succeed())

		ds.Spec.Exclusive = true
		err := k8sClient.Update(ctx, ds)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("exclusive is immutable"))
	})

	It("denies making an exclusive DataStore shared", func() {
		ds.Spec.Exclusive = true
		Expect(k8sClient.Create(ctx, ds)).To(Succeed())

		ds.Spec.Exclusive = false
		err := k8sClient.Update(ctx, ds)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("exclusive is immutable"))
	})
})

var _ = Describe("DataStore defragmentation validation", func() {
	var (
		ctx context.Context
		ds  *DataStore
	)

	BeforeEach(func() {
		ctx = context.Background()
		ds = &DataStore{
			ObjectMeta: metav1.ObjectMeta{GenerateName: "ds-defrag-"},
			Spec: DataStoreSpec{
				Driver:    EtcdDriver,
				Endpoints: Endpoints{"etcd-0:2379"},
				TLSConfig: &TLSConfig{
					CertificateAuthority: CertKeyPair{
						Certificate: ContentRef{Content: []byte("ca")},
						PrivateKey:  &ContentRef{Content: []byte("ca-key")},
					},
					ClientCertificate: &ClientCertificate{
						Certificate: ContentRef{Content: []byte("cert")},
						PrivateKey:  ContentRef{Content: []byte("key")},
					},
				},
			},
		}
	})

	AfterEach(func() {
		if ds.GetName() != "" {
			if err := k8sClient.Delete(ctx, ds); err != nil && !apierrors.IsNotFound(err) {
				Expect(err).NotTo(HaveOccurred())
			}
		}
	})

	It("defaults the etcd-defrag image and the Job deadline", func() {
		ds.Spec.Defragmentation = &DataStoreDefragmentation{Schedule: new("0 3 * * 0")}
		Expect(k8sClient.Create(ctx, ds)).To(Succeed())

		var got DataStore
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ds), &got)).To(Succeed())
		Expect(got.Spec.Defragmentation.Image).To(Equal(DataStoreDefragmentationDefaultImage))
		Expect(got.Spec.Defragmentation.ActiveDeadlineSeconds).To(Equal(new(int64(3600))))
		Expect(got.Spec.Defragmentation.JobsHistoryLimit).To(Equal(new(DataStoreDefragmentationDefaultJobsHistoryLimit)))
		Expect(got.Spec.Defragmentation.QuotaBackendBytes).NotTo(BeNil())
		Expect(got.Spec.Defragmentation.QuotaBackendBytes.String()).To(Equal(DataStoreDefragmentationDefaultQuotaBackendBytes))
		Expect(got.IsDefragmentationScheduled()).To(BeTrue())
	})

	It("keeps a custom image and its pull secrets", func() {
		ds.Spec.Defragmentation = &DataStoreDefragmentation{
			Schedule:         new("@daily"),
			Image:            "registry.example.com/etcd-defrag:v0.48.0",
			ImagePullSecrets: []corev1.LocalObjectReference{{Name: "registry"}},
		}
		Expect(k8sClient.Create(ctx, ds)).To(Succeed())

		var got DataStore
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ds), &got)).To(Succeed())
		Expect(got.Spec.Defragmentation.Image).To(Equal("registry.example.com/etcd-defrag:v0.48.0"))
		Expect(got.Spec.Defragmentation.ImagePullSecrets).To(Equal([]corev1.LocalObjectReference{{Name: "registry"}}))
	})

	It("keeps the etcd-defrag container resources", func() {
		resources := corev1.ResourceRequirements{
			Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m"), corev1.ResourceMemory: resource.MustParse("64Mi")},
			Limits:   corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("128Mi")},
		}
		ds.Spec.Defragmentation = &DataStoreDefragmentation{Schedule: new("@daily"), Resources: resources.DeepCopy()}
		Expect(k8sClient.Create(ctx, ds)).To(Succeed())

		var got DataStore
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(ds), &got)).To(Succeed())
		Expect(equality.Semantic.DeepEqual(got.Spec.Defragmentation.Resources, &resources)).To(BeTrue(), "%+v", got.Spec.Defragmentation.Resources)
	})

	It("denies resource claims for the etcd-defrag container", func() {
		ds.Spec.Defragmentation = &DataStoreDefragmentation{
			Schedule:  new("@daily"),
			Resources: &corev1.ResourceRequirements{Claims: []corev1.ResourceClaim{{Name: "gpu"}}},
		}

		err := k8sClient.Create(ctx, ds)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("resource claims are not supported by the defragmentation Job pod"))
	})

	It("accepts the settings without a schedule", func() {
		ds.Spec.Defragmentation = &DataStoreDefragmentation{ExtraArgs: []string{"--dry-run"}}
		Expect(k8sClient.Create(ctx, ds)).To(Succeed())
		Expect(ds.IsDefragmentationScheduled()).To(BeFalse())
	})

	It("denies the defragmentation with a driver other than etcd", func() {
		ds.Spec = DataStoreSpec{
			Driver:    KinePostgreSQLDriver,
			Endpoints: Endpoints{"postgresql:5432"},
			BasicAuth: &BasicAuth{
				Username: ContentRef{Content: []byte("user")},
				Password: ContentRef{Content: []byte("pass")},
			},
			Defragmentation: &DataStoreDefragmentation{Schedule: new("@daily")},
		}

		err := k8sClient.Create(ctx, ds)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("defragmentation is supported only with the etcd driver"))
	})

	It("accepts the rules of the etcd-defrag documentation", func() {
		for _, rule := range []string{
			"dbSize > dbQuota*80/100 || dbSize - dbSizeInUse > 200*1024*1024",
			"dbQuotaUsage > 0.8 || dbSizeFree > 200*1024*1024",
			"dbSize > dbQuota*80/100 && dbSize - dbSizeInUse > 200*1024*1024",
		} {
			candidate := ds.DeepCopy()
			candidate.Spec.Defragmentation = &DataStoreDefragmentation{Schedule: new("@daily"), Rule: rule}
			Expect(k8sClient.Create(ctx, candidate)).To(Succeed(), rule)
			Expect(k8sClient.Delete(ctx, candidate)).To(Succeed())
		}
	})

	It("accepts a rule not using the quota", func() {
		ds.Spec.Defragmentation = &DataStoreDefragmentation{
			Schedule: new("@daily"),
			Rule:     "dbSizeFree > 200*1024*1024 && !(dbSizeInUse == 0)",
		}
		Expect(k8sClient.Create(ctx, ds)).To(Succeed())
	})

	It("denies a rule with unknown variables", func() {
		ds.Spec.Defragmentation = &DataStoreDefragmentation{Schedule: new("@daily"), Rule: "dbsize > 1024 || dbSizeFree > 0"}

		err := k8sClient.Create(ctx, ds)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("the rule can use only the dbSize, dbSizeInUse, dbSizeFree, dbQuota, and dbQuotaUsage variables"))
	})

	It("denies a rule with unsupported characters", func() {
		ds.Spec.Defragmentation = &DataStoreDefragmentation{Schedule: new("@daily"), Rule: `dbSize > 0" --insecure-skip-tls-verify`}

		err := k8sClient.Create(ctx, ds)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("the rule can contain only variables, decimal numbers, operators, parentheses, and spaces"))
	})

	It("bounds the number of defragmentation Jobs retained", func() {
		for _, limit := range []int32{0, 101} {
			candidate := ds.DeepCopy()
			candidate.Spec.Defragmentation = &DataStoreDefragmentation{Schedule: new("@daily"), JobsHistoryLimit: new(limit)}

			err := k8sClient.Create(ctx, candidate)
			Expect(err).To(HaveOccurred(), "limit %d", limit)
			Expect(err.Error()).To(ContainSubstring("spec.defragmentation.jobsHistoryLimit"))
		}

		ds.Spec.Defragmentation = &DataStoreDefragmentation{Schedule: new("@daily"), JobsHistoryLimit: new(int32(1))}
		Expect(k8sClient.Create(ctx, ds)).To(Succeed())
	})

	It("denies an empty schedule", func() {
		ds.Spec.Defragmentation = &DataStoreDefragmentation{Schedule: new("")}

		err := k8sClient.Create(ctx, ds)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("spec.defragmentation.schedule"))
	})

	It("accepts quotaBackendBytes as a quantity, or as a number of bytes", func() {
		for _, quota := range []any{"8Gi", "8G", "8589934592", int64(8589934592)} {
			candidate := ds.DeepCopy()
			candidate.Spec.Defragmentation = &DataStoreDefragmentation{Schedule: new("@daily")}

			obj := defragmentationQuotaObject(candidate, quota)
			Expect(k8sClient.Create(ctx, obj)).To(Succeed(), "%v", quota)

			var got DataStore
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(obj), &got)).To(Succeed())
			Expect(got.Spec.Defragmentation.QuotaBackendBytes.Value()).To(BeNumerically(">", 0), "%v", quota)
			Expect(k8sClient.Delete(ctx, &got)).To(Succeed())
		}
	})

	It("denies quotaBackendBytes not being a positive whole number of bytes", func() {
		for _, quota := range []any{"0", "-1Gi", "500m", "1.5", "16E", int64(0), int64(-1)} {
			candidate := ds.DeepCopy()
			candidate.Spec.Defragmentation = &DataStoreDefragmentation{Schedule: new("@daily")}

			err := k8sClient.Create(ctx, defragmentationQuotaObject(candidate, quota))
			Expect(err).To(HaveOccurred(), "%v", quota)
			Expect(err.Error()).To(ContainSubstring("quotaBackendBytes must be a positive whole number of bytes, e.g. 8Gi"), "%v", quota)
		}
	})
})

// defragmentationQuotaObject sets the raw quotaBackendBytes value, a string or an integer, as users can write it:
// the typed client always serializes a resource.Quantity as a string.
func defragmentationQuotaObject(ds *DataStore, quota any) *unstructured.Unstructured {
	raw, err := runtime.DefaultUnstructuredConverter.ToUnstructured(ds)
	Expect(err).NotTo(HaveOccurred())

	obj := &unstructured.Unstructured{Object: raw}
	obj.SetGroupVersionKind(GroupVersion.WithKind("DataStore"))
	Expect(unstructured.SetNestedField(obj.Object, quota, "spec", "defragmentation", "quotaBackendBytes")).To(Succeed())

	return obj
}
