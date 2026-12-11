// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package controllers

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
)

const defragTestNamespace = "kamaji-system"

func newDefragTestDataStore(schedule *string) *kamajiv1alpha1.DataStore {
	return &kamajiv1alpha1.DataStore{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "default",
			UID:        "ds-uid",
			Generation: 3,
		},
		Spec: kamajiv1alpha1.DataStoreSpec{
			Driver:    kamajiv1alpha1.EtcdDriver,
			Endpoints: kamajiv1alpha1.Endpoints{"etcd-0.etcd.kamaji-system.svc:2379", "[2001:db8::1]:2379"},
			TLSConfig: &kamajiv1alpha1.TLSConfig{
				CertificateAuthority: kamajiv1alpha1.CertKeyPair{
					Certificate: kamajiv1alpha1.ContentRef{Content: []byte("ca-content")},
				},
				ClientCertificate: &kamajiv1alpha1.ClientCertificate{
					Certificate: kamajiv1alpha1.ContentRef{SecretRef: &kamajiv1alpha1.SecretReference{
						SecretReference: corev1.SecretReference{Name: "root-client-certs", Namespace: "etcd"},
						KeyPath:         "tls.crt",
					}},
					PrivateKey: kamajiv1alpha1.ContentRef{SecretRef: &kamajiv1alpha1.SecretReference{
						SecretReference: corev1.SecretReference{Name: "root-client-certs", Namespace: "etcd"},
						KeyPath:         "tls.key",
					}},
				},
			},
			Defragmentation: &kamajiv1alpha1.DataStoreDefragmentation{
				Schedule:              schedule,
				ActiveDeadlineSeconds: new(int64(3600)),
			},
		},
	}
}

func newDefragTestClient(t *testing.T, funcs *interceptor.Funcs, objects ...client.Object) client.WithWatch {
	t.Helper()

	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatalf("failed adding client-go scheme: %v", err)
	}

	if err := kamajiv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("failed adding kamaji scheme: %v", err)
	}

	rootClientCerts := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "root-client-certs", Namespace: "etcd"},
		Data:       map[string][]byte{"tls.crt": []byte("crt-content"), "tls.key": []byte("key-content")},
	}

	builder := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(append(objects, rootClientCerts)...).
		WithStatusSubresource(&kamajiv1alpha1.DataStore{}, &batchv1.CronJob{}, &batchv1.Job{})

	if funcs != nil {
		builder = builder.WithInterceptorFuncs(*funcs)
	}

	return builder.Build()
}

func reconcileDefragmentation(t *testing.T, r *DataStoreDefragmentation) {
	t.Helper()

	if _, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: types.NamespacedName{Name: "default"}}); err != nil {
		t.Fatalf("Reconcile returned error: %v", err)
	}
}

func getDefragTestDataStore(t *testing.T, cl client.Client) *kamajiv1alpha1.DataStore {
	t.Helper()

	var ds kamajiv1alpha1.DataStore
	if err := cl.Get(t.Context(), types.NamespacedName{Name: "default"}, &ds); err != nil {
		t.Fatalf("failed getting DataStore: %v", err)
	}

	return &ds
}

func assertDefragCondition(t *testing.T, ds *kamajiv1alpha1.DataStore, status metav1.ConditionStatus, reason string) *metav1.Condition {
	t.Helper()

	condition := meta.FindStatusCondition(ds.Status.Conditions, kamajiv1alpha1.DataStoreConditionDefragmentationType)
	if condition == nil {
		t.Fatalf("expected a defragmentation condition, got none")
	}

	if condition.Status != status || condition.Reason != reason {
		t.Fatalf("expected defragmentation condition %s/%s, got %s/%s: %s", status, reason, condition.Status, condition.Reason, condition.Message)
	}

	if condition.ObservedGeneration != ds.Generation {
		t.Fatalf("expected condition observedGeneration %d, got %d", ds.Generation, condition.ObservedGeneration)
	}

	return condition
}

func TestDataStoreDefragmentationCreatesCronJob(t *testing.T) {
	t.Parallel()

	ds := newDefragTestDataStore(new("0 3 * * 0"))
	ds.Spec.Defragmentation.TimeZone = new("Europe/Rome")
	ds.Spec.Defragmentation.ImagePullSecrets = []corev1.LocalObjectReference{{Name: "ghcr"}}
	ds.Spec.Defragmentation.Rule = "dbQuotaUsage > 0.8 || dbSizeFree > 200*1024*1024"
	ds.Spec.Defragmentation.QuotaBackendBytes = new(resource.MustParse("16Gi"))
	ds.Spec.Defragmentation.ExtraArgs = []string{"--command-timeout=5m"}

	cl := newDefragTestClient(t, nil, ds)
	r := &DataStoreDefragmentation{Client: cl, APIReader: cl, KamajiNamespace: defragTestNamespace}

	reconcileDefragmentation(t, r)

	var secret corev1.Secret
	if err := cl.Get(t.Context(), types.NamespacedName{Namespace: defragTestNamespace, Name: "defrag-ds-uid"}, &secret); err != nil {
		t.Fatalf("failed getting the credentials Secret: %v", err)
	}

	wantData := map[string][]byte{"ca.crt": []byte("ca-content"), "tls.crt": []byte("crt-content"), "tls.key": []byte("key-content")}
	if !reflect.DeepEqual(secret.Data, wantData) {
		t.Fatalf("credentials Secret data = %v, want %v", secret.Data, wantData)
	}

	if !metav1.IsControlledBy(&secret, ds) {
		t.Fatalf("credentials Secret is not controlled by the DataStore: %+v", secret.OwnerReferences)
	}

	var cronJob batchv1.CronJob
	if err := cl.Get(t.Context(), types.NamespacedName{Namespace: defragTestNamespace, Name: "defrag-ds-uid"}, &cronJob); err != nil {
		t.Fatalf("failed getting the CronJob: %v", err)
	}

	if !metav1.IsControlledBy(&cronJob, ds) {
		t.Fatalf("CronJob is not controlled by the DataStore: %+v", cronJob.OwnerReferences)
	}

	if cronJob.Spec.Schedule != "0 3 * * 0" || ptr.Deref(cronJob.Spec.TimeZone, "") != "Europe/Rome" {
		t.Fatalf("unexpected CronJob schedule %q, time zone %v", cronJob.Spec.Schedule, cronJob.Spec.TimeZone)
	}

	if cronJob.Spec.ConcurrencyPolicy != batchv1.ForbidConcurrent {
		t.Fatalf("CronJob concurrency policy = %s, want Forbid", cronJob.Spec.ConcurrencyPolicy)
	}

	if ptr.Deref(cronJob.Spec.SuccessfulJobsHistoryLimit, 0) != 10 || ptr.Deref(cronJob.Spec.FailedJobsHistoryLimit, 0) != 10 {
		t.Fatalf("CronJob history limits = %v/%v, want the default 10", cronJob.Spec.SuccessfulJobsHistoryLimit, cronJob.Spec.FailedJobsHistoryLimit)
	}

	if cronJob.Spec.JobTemplate.Annotations[defragmentationDataStoreAnnotation] != "default" || cronJob.Spec.JobTemplate.Labels[defragmentationComponentLabel] != defragmentationComponent {
		t.Fatalf("unexpected Job template metadata: %+v", cronJob.Spec.JobTemplate.ObjectMeta)
	}

	jobSpec := cronJob.Spec.JobTemplate.Spec
	if ptr.Deref(jobSpec.BackoffLimit, -1) != 0 || ptr.Deref(jobSpec.ActiveDeadlineSeconds, 0) != 3600 {
		t.Fatalf("unexpected Job backoff limit %v, active deadline %v", jobSpec.BackoffLimit, jobSpec.ActiveDeadlineSeconds)
	}

	podSpec := jobSpec.Template.Spec
	if !reflect.DeepEqual(podSpec.ImagePullSecrets, []corev1.LocalObjectReference{{Name: "ghcr"}}) {
		t.Fatalf("pod image pull secrets = %v", podSpec.ImagePullSecrets)
	}

	if ptr.Deref(podSpec.AutomountServiceAccountToken, true) || podSpec.ServiceAccountName != "" {
		t.Fatalf("the defragmentation pod must not get a ServiceAccount token, got automount %v, ServiceAccount %q", podSpec.AutomountServiceAccountToken, podSpec.ServiceAccountName)
	}

	if !ptr.Deref(podSpec.SecurityContext.RunAsNonRoot, false) {
		t.Fatalf("pod must run as non-root by default: %+v", podSpec.SecurityContext)
	}

	if len(podSpec.Volumes) != 1 || podSpec.Volumes[0].Secret == nil || podSpec.Volumes[0].Secret.SecretName != "defrag-ds-uid" {
		t.Fatalf("unexpected pod volumes %+v", podSpec.Volumes)
	}

	container := podSpec.Containers[0]
	if container.Image != kamajiv1alpha1.DataStoreDefragmentationDefaultImage {
		t.Fatalf("container image = %q, want the default %q", container.Image, kamajiv1alpha1.DataStoreDefragmentationDefaultImage)
	}

	if container.TerminationMessagePolicy != corev1.TerminationMessageFallbackToLogsOnError {
		t.Fatalf("container termination message policy = %s", container.TerminationMessagePolicy)
	}

	wantArgs := []string{
		"--endpoints=https://etcd-0.etcd.kamaji-system.svc:2379,https://[2001:db8::1]:2379",
		"--cluster",
		"--cacert=/etc/etcd-defrag/ca.crt",
		"--cert=/etc/etcd-defrag/tls.crt",
		"--key=/etc/etcd-defrag/tls.key",
		"--compaction=false",
		"--continue-on-error=false",
		"--etcd-storage-quota-bytes=17179869184",
		"--defrag-rule=dbQuotaUsage > 0.8 || dbSizeFree > 200*1024*1024",
		"--command-timeout=5m",
	}
	if !reflect.DeepEqual(container.Args, wantArgs) {
		t.Fatalf("container args = %v, want %v", container.Args, wantArgs)
	}

	got := getDefragTestDataStore(t, cl)
	if got.Status.Defragmentation == nil || got.Status.Defragmentation.CronJob != "kamaji-system/defrag-ds-uid" {
		t.Fatalf("unexpected defragmentation status %+v", got.Status.Defragmentation)
	}

	assertDefragCondition(t, got, metav1.ConditionTrue, defragmentationReasonScheduled)
}

func TestDataStoreDefragmentationCustomImage(t *testing.T) {
	t.Parallel()

	ds := newDefragTestDataStore(new("@daily"))
	ds.Spec.Defragmentation.Image = "registry.example.com/etcd-defrag:v0.48.0"

	cl := newDefragTestClient(t, nil, ds)
	r := &DataStoreDefragmentation{Client: cl, APIReader: cl, KamajiNamespace: defragTestNamespace}

	reconcileDefragmentation(t, r)

	var cronJob batchv1.CronJob
	if err := cl.Get(t.Context(), types.NamespacedName{Namespace: defragTestNamespace, Name: "defrag-ds-uid"}, &cronJob); err != nil {
		t.Fatalf("failed getting the CronJob: %v", err)
	}

	if image := cronJob.Spec.JobTemplate.Spec.Template.Spec.Containers[0].Image; image != "registry.example.com/etcd-defrag:v0.48.0" {
		t.Fatalf("container image = %q", image)
	}
}

func TestDataStoreDefragmentationResources(t *testing.T) {
	t.Parallel()

	resources := corev1.ResourceRequirements{
		Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m"), corev1.ResourceMemory: resource.MustParse("64Mi")},
		Limits:   corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("128Mi")},
	}

	ds := newDefragTestDataStore(new("@daily"))
	ds.Spec.Defragmentation.Resources = resources.DeepCopy()

	cl := newDefragTestClient(t, nil, ds)
	r := &DataStoreDefragmentation{Client: cl, APIReader: cl, KamajiNamespace: defragTestNamespace}
	key := types.NamespacedName{Namespace: defragTestNamespace, Name: "defrag-ds-uid"}

	reconcileDefragmentation(t, r)

	var cronJob batchv1.CronJob
	if err := cl.Get(t.Context(), key, &cronJob); err != nil {
		t.Fatalf("failed getting the CronJob: %v", err)
	}

	if got := cronJob.Spec.JobTemplate.Spec.Template.Spec.Containers[0].Resources; !equality.Semantic.DeepEqual(got, resources) {
		t.Fatalf("container resources = %+v, want %+v", got, resources)
	}

	resourceVersion := cronJob.GetResourceVersion()

	reconcileDefragmentation(t, r)

	if err := cl.Get(t.Context(), key, &cronJob); err != nil {
		t.Fatalf("failed getting the CronJob: %v", err)
	}

	if cronJob.GetResourceVersion() != resourceVersion {
		t.Fatalf("CronJob updated with unchanged resources, resource version %s, want %s", cronJob.GetResourceVersion(), resourceVersion)
	}

	got := getDefragTestDataStore(t, cl)
	got.Spec.Defragmentation.Resources = nil

	if err := cl.Update(t.Context(), got); err != nil {
		t.Fatalf("failed updating the DataStore: %v", err)
	}

	reconcileDefragmentation(t, r)

	if err := cl.Get(t.Context(), key, &cronJob); err != nil {
		t.Fatalf("failed getting the CronJob: %v", err)
	}

	if got := cronJob.Spec.JobTemplate.Spec.Template.Spec.Containers[0].Resources; !equality.Semantic.DeepEqual(got, corev1.ResourceRequirements{}) {
		t.Fatalf("container resources = %+v, want none once unset in the DataStore", got)
	}
}

func TestDataStoreDefragmentationDefaultsQuota(t *testing.T) {
	t.Parallel()

	ds := newDefragTestDataStore(new("@daily"))

	cl := newDefragTestClient(t, nil, ds)
	r := &DataStoreDefragmentation{Client: cl, APIReader: cl, KamajiNamespace: defragTestNamespace}

	reconcileDefragmentation(t, r)

	var cronJob batchv1.CronJob
	if err := cl.Get(t.Context(), types.NamespacedName{Namespace: defragTestNamespace, Name: "defrag-ds-uid"}, &cronJob); err != nil {
		t.Fatalf("failed getting the CronJob: %v", err)
	}

	if args := cronJob.Spec.JobTemplate.Spec.Template.Spec.Containers[0].Args; !slices.Contains(args, "--etcd-storage-quota-bytes=8589934592") {
		t.Fatalf("container args = %v, want the 8Gi default quota", args)
	}
}

func TestDataStoreDefragmentationRetriesStatusConflict(t *testing.T) {
	t.Parallel()

	var statusUpdates int

	funcs := &interceptor.Funcs{
		SubResourceUpdate: func(ctx context.Context, c client.Client, subResourceName string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
			statusUpdates++

			if statusUpdates == 1 {
				// The DataStore controller writes its part of the status meanwhile.
				var latest kamajiv1alpha1.DataStore
				if err := c.Get(ctx, client.ObjectKeyFromObject(obj), &latest); err != nil {
					return err
				}

				latest.Status.Ready = true
				meta.SetStatusCondition(&latest.Status.Conditions, metav1.Condition{
					Type:    kamajiv1alpha1.DataStoreConditionValidType,
					Status:  metav1.ConditionTrue,
					Reason:  "DataStoreValidated",
					Message: "The DataStore is valid.",
				})

				if err := c.Status().Update(ctx, &latest); err != nil {
					return err
				}
			}

			return c.SubResource(subResourceName).Update(ctx, obj, opts...)
		},
	}

	ds := newDefragTestDataStore(new("@daily"))

	cl := newDefragTestClient(t, funcs, ds)
	r := &DataStoreDefragmentation{Client: cl, APIReader: cl, KamajiNamespace: defragTestNamespace}

	reconcileDefragmentation(t, r)

	if statusUpdates != 2 {
		t.Fatalf("status updates = %d, want a conflicting one and its retry", statusUpdates)
	}

	got := getDefragTestDataStore(t, cl)
	if got.Status.Defragmentation == nil || got.Status.Defragmentation.CronJob != "kamaji-system/defrag-ds-uid" {
		t.Fatalf("unexpected defragmentation status %+v", got.Status.Defragmentation)
	}

	assertDefragCondition(t, got, metav1.ConditionTrue, "DefragmentationScheduled")

	if !got.Status.Ready || !meta.IsStatusConditionTrue(got.Status.Conditions, kamajiv1alpha1.DataStoreConditionValidType) {
		t.Fatalf("the status written by the DataStore controller was lost: %+v", got.Status)
	}
}

func TestDataStoreDefragmentationUnscheduledDeletesCronJob(t *testing.T) {
	t.Parallel()

	ds := newDefragTestDataStore(new("@daily"))

	cl := newDefragTestClient(t, nil, ds)
	r := &DataStoreDefragmentation{Client: cl, APIReader: cl, KamajiNamespace: defragTestNamespace}

	reconcileDefragmentation(t, r)

	got := getDefragTestDataStore(t, cl)
	got.Spec.Defragmentation.Schedule = nil

	if err := cl.Update(t.Context(), got); err != nil {
		t.Fatalf("failed removing the schedule: %v", err)
	}

	reconcileDefragmentation(t, r)

	key := types.NamespacedName{Namespace: defragTestNamespace, Name: "defrag-ds-uid"}
	if err := cl.Get(t.Context(), key, &batchv1.CronJob{}); !apierrors.IsNotFound(err) {
		t.Fatalf("expected the CronJob to be deleted, got %v", err)
	}

	if err := cl.Get(t.Context(), key, &corev1.Secret{}); !apierrors.IsNotFound(err) {
		t.Fatalf("expected the credentials Secret to be deleted, got %v", err)
	}

	got = getDefragTestDataStore(t, cl)
	if got.Status.Defragmentation != nil {
		t.Fatalf("expected no defragmentation status, got %+v", got.Status.Defragmentation)
	}

	if condition := meta.FindStatusCondition(got.Status.Conditions, kamajiv1alpha1.DataStoreConditionDefragmentationType); condition != nil {
		t.Fatalf("expected no defragmentation condition, got %+v", condition)
	}
}

func TestDataStoreDefragmentationLeavesUnownedObjects(t *testing.T) {
	t.Parallel()

	ds := newDefragTestDataStore(nil)
	unowned := &batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Name: "defrag-ds-uid", Namespace: defragTestNamespace}}

	cl := newDefragTestClient(t, nil, ds, unowned)
	r := &DataStoreDefragmentation{Client: cl, APIReader: cl, KamajiNamespace: defragTestNamespace}

	reconcileDefragmentation(t, r)

	if err := cl.Get(t.Context(), client.ObjectKeyFromObject(unowned), &batchv1.CronJob{}); err != nil {
		t.Fatalf("expected the unowned CronJob to be left in place, got %v", err)
	}
}

func newDefragTestJob(t *testing.T, cl client.Client, name string, created time.Time, status batchv1.JobStatus) *batchv1.Job {
	t.Helper()

	var cronJob batchv1.CronJob
	if err := cl.Get(t.Context(), types.NamespacedName{Namespace: defragTestNamespace, Name: "defrag-ds-uid"}, &cronJob); err != nil {
		t.Fatalf("failed getting the CronJob: %v", err)
	}

	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:              name,
			Namespace:         defragTestNamespace,
			UID:               types.UID(name + "-uid"),
			CreationTimestamp: metav1.NewTime(created),
			Labels:            defragmentationLabels(),
			Annotations:       map[string]string{defragmentationDataStoreAnnotation: "default"},
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: "batch/v1",
				Kind:       "CronJob",
				Name:       cronJob.Name,
				UID:        cronJob.UID,
				Controller: new(true),
			}},
		},
	}

	if err := cl.Create(t.Context(), job); err != nil {
		t.Fatalf("failed creating the Job: %v", err)
	}

	job.Status = status
	if err := cl.Status().Update(t.Context(), job); err != nil {
		t.Fatalf("failed updating the Job status: %v", err)
	}

	return job
}

func TestDataStoreDefragmentationReportsRunningJob(t *testing.T) {
	t.Parallel()

	ds := newDefragTestDataStore(new("@daily"))

	cl := newDefragTestClient(t, nil, ds)
	r := &DataStoreDefragmentation{Client: cl, APIReader: cl, KamajiNamespace: defragTestNamespace}

	reconcileDefragmentation(t, r)

	now := time.Now().Truncate(time.Second)
	newDefragTestJob(t, cl, "defrag-ds-uid-1", now.Add(-time.Hour), batchv1.JobStatus{
		StartTime:  new(metav1.NewTime(now.Add(-time.Hour))),
		Conditions: []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}},
	})
	newDefragTestJob(t, cl, "defrag-ds-uid-2", now, batchv1.JobStatus{StartTime: new(metav1.NewTime(now)), Active: 1})

	reconcileDefragmentation(t, r)

	got := getDefragTestDataStore(t, cl)

	execution := got.Status.Defragmentation.LastExecution
	if execution == nil || execution.JobName != "defrag-ds-uid-2" || execution.Result != kamajiv1alpha1.DataStoreDefragmentationRunning {
		t.Fatalf("expected the latest Job to be running, got %+v", execution)
	}

	if !execution.StartTime.Equal(new(metav1.NewTime(now))) {
		t.Fatalf("execution start time = %v, want %v", execution.StartTime, now)
	}

	assertDefragCondition(t, got, metav1.ConditionUnknown, defragmentationReasonRunning)
}

func TestDataStoreDefragmentationReportsFailedJobOutput(t *testing.T) {
	t.Parallel()

	ds := newDefragTestDataStore(new("@daily"))

	cl := newDefragTestClient(t, nil, ds)
	r := &DataStoreDefragmentation{Client: cl, APIReader: cl, KamajiNamespace: defragTestNamespace}

	reconcileDefragmentation(t, r)

	failedAt := metav1.NewTime(time.Now().Truncate(time.Second))
	job := newDefragTestJob(t, cl, "defrag-ds-uid-1", time.Now(), batchv1.JobStatus{
		Conditions: []batchv1.JobCondition{{
			Type:               batchv1.JobFailed,
			Status:             corev1.ConditionTrue,
			Reason:             "BackoffLimitExceeded",
			Message:            "Job has reached the specified backoff limit",
			LastTransitionTime: failedAt,
		}},
	})

	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "defrag-ds-uid-1-abcde",
			Namespace: defragTestNamespace,
			Labels:    map[string]string{defragmentationJobNameLabel: job.Name},
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: "batch/v1",
				Kind:       "Job",
				Name:       job.Name,
				UID:        job.UID,
				Controller: new(true),
			}},
		},
		Status: corev1.PodStatus{
			ContainerStatuses: []corev1.ContainerStatus{{
				Name: defragmentationContainerName,
				State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{
					ExitCode: 1,
					Message:  "endpoint: https://etcd-1:2379, health: false\n",
				}},
			}},
		},
	}
	if err := cl.Create(t.Context(), pod); err != nil {
		t.Fatalf("failed creating the Pod: %v", err)
	}

	reconcileDefragmentation(t, r)

	got := getDefragTestDataStore(t, cl)

	execution := got.Status.Defragmentation.LastExecution
	if execution == nil || execution.Result != kamajiv1alpha1.DataStoreDefragmentationFailed {
		t.Fatalf("expected a failed execution, got %+v", execution)
	}

	wantError := "BackoffLimitExceeded: Job has reached the specified backoff limit\nendpoint: https://etcd-1:2379, health: false"
	if execution.Error != wantError {
		t.Fatalf("execution error = %q, want %q", execution.Error, wantError)
	}

	if !execution.CompletionTime.Equal(&failedAt) {
		t.Fatalf("execution completion time = %v, want %v", execution.CompletionTime, failedAt)
	}

	condition := assertDefragCondition(t, got, metav1.ConditionFalse, defragmentationReasonFailed)
	if !strings.Contains(condition.Message, "health: false") {
		t.Fatalf("expected the condition message to report the etcd-defrag output, got %q", condition.Message)
	}
}

func TestDataStoreDefragmentationKeepsFinalExecution(t *testing.T) {
	t.Parallel()

	ds := newDefragTestDataStore(new("@daily"))

	listedPods := 0
	cl := newDefragTestClient(t, &interceptor.Funcs{
		List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			if _, ok := list.(*corev1.PodList); ok {
				listedPods++
			}

			return c.List(ctx, list, opts...)
		},
	}, ds)
	r := &DataStoreDefragmentation{Client: cl, APIReader: cl, KamajiNamespace: defragTestNamespace}

	reconcileDefragmentation(t, r)

	newDefragTestJob(t, cl, "defrag-ds-uid-1", time.Now(), batchv1.JobStatus{
		Conditions: []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Reason: "DeadlineExceeded"}},
	})

	reconcileDefragmentation(t, r)
	reconcileDefragmentation(t, r)

	if listedPods != 1 {
		t.Fatalf("expected the Pods of the failed Job to be listed once, got %d", listedPods)
	}

	got := getDefragTestDataStore(t, cl)
	if execution := got.Status.Defragmentation.LastExecution; execution == nil || execution.Error != "DeadlineExceeded: " {
		t.Fatalf("unexpected execution %+v", execution)
	}
}

func TestDataStoreDefragmentationReportsDeletedRunningJob(t *testing.T) {
	t.Parallel()

	for name, withOlderJob := range map[string]bool{"without other Jobs": false, "with an older Job retained": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			ds := newDefragTestDataStore(new("@daily"))

			cl := newDefragTestClient(t, nil, ds)
			r := &DataStoreDefragmentation{Client: cl, APIReader: cl, KamajiNamespace: defragTestNamespace}

			reconcileDefragmentation(t, r)

			now := time.Now().Truncate(time.Second)
			if withOlderJob {
				newDefragTestJob(t, cl, "defrag-ds-uid-1", now.Add(-24*time.Hour), batchv1.JobStatus{
					StartTime:  new(metav1.NewTime(now.Add(-24 * time.Hour))),
					Conditions: []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}},
				})
			}

			running := newDefragTestJob(t, cl, "defrag-ds-uid-2", now, batchv1.JobStatus{StartTime: new(metav1.NewTime(now)), Active: 1})

			reconcileDefragmentation(t, r)
			assertDefragCondition(t, getDefragTestDataStore(t, cl), metav1.ConditionUnknown, defragmentationReasonRunning)

			// Stopping a stuck defragmentation by hand.
			if err := cl.Delete(t.Context(), running); err != nil {
				t.Fatalf("failed deleting the running Job: %v", err)
			}

			reconcileDefragmentation(t, r)

			got := getDefragTestDataStore(t, cl)

			execution := got.Status.Defragmentation.LastExecution
			if execution == nil || execution.JobName != "defrag-ds-uid-2" || execution.Result != kamajiv1alpha1.DataStoreDefragmentationFailed {
				t.Fatalf("expected the deleted Job to be reported as failed, got %+v", execution)
			}

			if execution.Error != defragmentationJobDeletedError || execution.CompletionTime != nil {
				t.Fatalf("unexpected error %q, completion time %v", execution.Error, execution.CompletionTime)
			}

			condition := assertDefragCondition(t, got, metav1.ConditionFalse, defragmentationReasonFailed)
			if !strings.Contains(condition.Message, "deleted before completing") {
				t.Fatalf("unexpected condition message %q", condition.Message)
			}

			// The next Job takes its place.
			newDefragTestJob(t, cl, "defrag-ds-uid-3", now.Add(time.Hour), batchv1.JobStatus{StartTime: new(metav1.NewTime(now.Add(time.Hour))), Active: 1})

			reconcileDefragmentation(t, r)

			got = getDefragTestDataStore(t, cl)
			if execution = got.Status.Defragmentation.LastExecution; execution == nil || execution.JobName != "defrag-ds-uid-3" || execution.Result != kamajiv1alpha1.DataStoreDefragmentationRunning {
				t.Fatalf("expected the next Job to be reported, got %+v", execution)
			}

			assertDefragCondition(t, got, metav1.ConditionUnknown, defragmentationReasonRunning)
		})
	}
}

func TestDataStoreDefragmentationKeepsDeletedJobOutcome(t *testing.T) {
	t.Parallel()

	ds := newDefragTestDataStore(new("@daily"))

	cl := newDefragTestClient(t, nil, ds)
	r := &DataStoreDefragmentation{Client: cl, APIReader: cl, KamajiNamespace: defragTestNamespace}

	reconcileDefragmentation(t, r)

	now := time.Now().Truncate(time.Second)
	newDefragTestJob(t, cl, "defrag-ds-uid-1", now.Add(-24*time.Hour), batchv1.JobStatus{
		StartTime:  new(metav1.NewTime(now.Add(-24 * time.Hour))),
		Conditions: []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}},
	})
	failed := newDefragTestJob(t, cl, "defrag-ds-uid-2", now, batchv1.JobStatus{
		StartTime:  new(metav1.NewTime(now)),
		Conditions: []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Reason: "DeadlineExceeded"}},
	})

	reconcileDefragmentation(t, r)

	if err := cl.Delete(t.Context(), failed); err != nil {
		t.Fatalf("failed deleting the failed Job: %v", err)
	}

	reconcileDefragmentation(t, r)

	// The older Job retained doesn't take the place of the most recent one.
	got := getDefragTestDataStore(t, cl)
	if execution := got.Status.Defragmentation.LastExecution; execution == nil || execution.JobName != "defrag-ds-uid-2" || execution.Error != "DeadlineExceeded: " {
		t.Fatalf("expected the outcome of the deleted Job to be kept, got %+v", execution)
	}

	assertDefragCondition(t, got, metav1.ConditionFalse, defragmentationReasonFailed)
}

func TestIsJobMoreRecent(t *testing.T) {
	t.Parallel()

	started := time.Now().Truncate(time.Second)

	for name, tc := range map[string]struct {
		created   time.Time
		startTime *metav1.Time
		want      bool
	}{
		"created after the execution started":        {created: started.Add(time.Minute), startTime: new(metav1.NewTime(started)), want: true},
		"created when the execution started":         {created: started, startTime: new(metav1.NewTime(started)), want: false},
		"created before the execution started":       {created: started.Add(-time.Minute), startTime: new(metav1.NewTime(started)), want: false},
		"execution without start time, any Job wins": {created: started.Add(-time.Hour), startTime: nil, want: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{CreationTimestamp: metav1.NewTime(tc.created)}}
			execution := &kamajiv1alpha1.DataStoreDefragmentationExecution{StartTime: tc.startTime}

			if got := isJobMoreRecent(job, execution); got != tc.want {
				t.Fatalf("isJobMoreRecent() = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestDataStoreDefragmentationReportsCronJobFailure(t *testing.T) {
	t.Parallel()

	ds := newDefragTestDataStore(new("not a schedule"))

	cl := newDefragTestClient(t, &interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if _, ok := obj.(*batchv1.CronJob); ok {
				return apierrors.NewInvalid(schema.GroupKind{Group: "batch", Kind: "CronJob"}, obj.GetName(), field.ErrorList{
					field.Invalid(field.NewPath("spec", "schedule"), "not a schedule", "unparseable schedule"),
				})
			}

			return c.Create(ctx, obj, opts...)
		},
	}, ds)
	r := &DataStoreDefragmentation{Client: cl, APIReader: cl, KamajiNamespace: defragTestNamespace}

	// An invalid CronJob is not retried: it's reported in the status.
	reconcileDefragmentation(t, r)

	condition := assertDefragCondition(t, getDefragTestDataStore(t, cl), metav1.ConditionFalse, defragmentationReasonReconciliationFailed)
	if !strings.Contains(condition.Message, "unparseable schedule") {
		t.Fatalf("expected the condition message to report the invalid schedule, got %q", condition.Message)
	}
}

func TestDataStoreDefragmentationRetriesTransientFailure(t *testing.T) {
	t.Parallel()

	ds := newDefragTestDataStore(new("@daily"))
	ds.Spec.TLSConfig.ClientCertificate.Certificate.SecretRef.Name = "missing"

	cl := newDefragTestClient(t, nil, ds)
	r := &DataStoreDefragmentation{Client: cl, APIReader: cl, KamajiNamespace: defragTestNamespace}

	_, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: types.NamespacedName{Name: "default"}})
	if !apierrors.IsNotFound(err) {
		t.Fatalf("expected the missing Secret error to be returned for a retry, got %v", err)
	}

	condition := assertDefragCondition(t, getDefragTestDataStore(t, cl), metav1.ConditionFalse, defragmentationReasonReconciliationFailed)
	if !strings.Contains(condition.Message, "cannot retrieve the DataStore client certificate") {
		t.Fatalf("unexpected condition message %q", condition.Message)
	}
}

func TestDataStoreDefragmentationSkipsPaused(t *testing.T) {
	t.Parallel()

	ds := newDefragTestDataStore(new("@daily"))
	ds.Annotations = map[string]string{kamajiv1alpha1.PausedReconciliationAnnotation: ""}

	cl := newDefragTestClient(t, nil, ds)
	r := &DataStoreDefragmentation{Client: cl, APIReader: cl, KamajiNamespace: defragTestNamespace}

	reconcileDefragmentation(t, r)

	if err := cl.Get(t.Context(), types.NamespacedName{Namespace: defragTestNamespace, Name: "defrag-ds-uid"}, &batchv1.CronJob{}); !apierrors.IsNotFound(err) {
		t.Fatalf("expected no CronJob for a paused DataStore, got %v", err)
	}
}

func TestDataStoreDefragmentationPrunesOlderJobs(t *testing.T) {
	t.Parallel()

	ds := newDefragTestDataStore(new("@hourly"))
	ds.Spec.Defragmentation.JobsHistoryLimit = new(int32(3))

	cl := newDefragTestClient(t, nil, ds)
	r := &DataStoreDefragmentation{Client: cl, APIReader: cl, KamajiNamespace: defragTestNamespace}

	reconcileDefragmentation(t, r)

	var cronJob batchv1.CronJob
	if err := cl.Get(t.Context(), types.NamespacedName{Namespace: defragTestNamespace, Name: "defrag-ds-uid"}, &cronJob); err != nil {
		t.Fatalf("failed getting the CronJob: %v", err)
	}

	if ptr.Deref(cronJob.Spec.SuccessfulJobsHistoryLimit, 0) != 3 || ptr.Deref(cronJob.Spec.FailedJobsHistoryLimit, 0) != 3 {
		t.Fatalf("CronJob history limits = %v/%v, want 3", cronJob.Spec.SuccessfulJobsHistoryLimit, cronJob.Spec.FailedJobsHistoryLimit)
	}

	succeeded := batchv1.JobStatus{Conditions: []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}}}
	failed := batchv1.JobStatus{Conditions: []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Reason: "DeadlineExceeded"}}}
	// FailureTarget is set before the Job is failed: it isn't finished yet.
	failing := batchv1.JobStatus{Active: 1, Conditions: []batchv1.JobCondition{{Type: batchv1.JobFailureTarget, Status: corev1.ConditionTrue}}}

	start := time.Now().Add(-24 * time.Hour).Truncate(time.Second)
	// Created in order: the oldest first.
	statuses := map[string]batchv1.JobStatus{
		"defrag-ds-uid-01": succeeded,
		"defrag-ds-uid-02": failed,
		"defrag-ds-uid-03": failing,
		"defrag-ds-uid-04": succeeded,
		"defrag-ds-uid-05": failed,
		"defrag-ds-uid-06": succeeded,
		"defrag-ds-uid-07": succeeded,
	}
	for i, name := range []string{"defrag-ds-uid-01", "defrag-ds-uid-02", "defrag-ds-uid-03", "defrag-ds-uid-04", "defrag-ds-uid-05", "defrag-ds-uid-06", "defrag-ds-uid-07"} {
		newDefragTestJob(t, cl, name, start.Add(time.Duration(i)*time.Hour), statuses[name])
	}
	// A Job of another CronJob, matching the labels, is never pruned.
	foreign := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "defrag-other-uid-01",
			Namespace:         defragTestNamespace,
			CreationTimestamp: metav1.NewTime(start.Add(-time.Hour)),
			Labels:            defragmentationLabels(),
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: "batch/v1",
				Kind:       "CronJob",
				Name:       "defrag-other-uid",
				UID:        "other-uid",
				Controller: new(true),
			}},
		},
	}
	if err := cl.Create(t.Context(), foreign); err != nil {
		t.Fatalf("failed creating the foreign Job: %v", err)
	}

	reconcileDefragmentation(t, r)

	var jobs batchv1.JobList
	if err := cl.List(t.Context(), &jobs, client.InNamespace(defragTestNamespace)); err != nil {
		t.Fatalf("failed listing the Jobs: %v", err)
	}

	remaining := make([]string, 0, len(jobs.Items))
	for _, job := range jobs.Items {
		remaining = append(remaining, job.GetName())
	}

	slices.Sort(remaining)

	// The three most recent ones are retained, along with the older one still running.
	want := []string{"defrag-ds-uid-03", "defrag-ds-uid-05", "defrag-ds-uid-06", "defrag-ds-uid-07", "defrag-other-uid-01"}
	if !reflect.DeepEqual(remaining, want) {
		t.Fatalf("remaining Jobs = %v, want %v", remaining, want)
	}

	got := getDefragTestDataStore(t, cl)
	if execution := got.Status.Defragmentation.LastExecution; execution == nil || execution.JobName != "defrag-ds-uid-07" || execution.Result != kamajiv1alpha1.DataStoreDefragmentationSucceeded {
		t.Fatalf("expected the most recent Job outcome in the status, got %+v", execution)
	}

	assertDefragCondition(t, got, metav1.ConditionTrue, defragmentationReasonSucceeded)
}

func TestDataStoreDefragmentationReportsPruningFailure(t *testing.T) {
	t.Parallel()

	ds := newDefragTestDataStore(new("@hourly"))
	ds.Spec.Defragmentation.JobsHistoryLimit = new(int32(1))

	cl := newDefragTestClient(t, &interceptor.Funcs{
		Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
			if _, ok := obj.(*batchv1.Job); ok {
				return apierrors.NewForbidden(schema.GroupResource{Group: "batch", Resource: "jobs"}, obj.GetName(), errors.New("RBAC"))
			}

			return c.Delete(ctx, obj, opts...)
		},
	}, ds)
	r := &DataStoreDefragmentation{Client: cl, APIReader: cl, KamajiNamespace: defragTestNamespace}

	reconcileDefragmentation(t, r)

	succeeded := batchv1.JobStatus{Conditions: []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}}}
	newDefragTestJob(t, cl, "defrag-ds-uid-1", time.Now().Add(-time.Hour), succeeded)
	newDefragTestJob(t, cl, "defrag-ds-uid-2", time.Now(), succeeded)

	if _, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: types.NamespacedName{Name: "default"}}); !apierrors.IsForbidden(err) {
		t.Fatalf("expected the pruning error to be returned for a retry, got %v", err)
	}

	got := getDefragTestDataStore(t, cl)
	if execution := got.Status.Defragmentation.LastExecution; execution == nil || execution.JobName != "defrag-ds-uid-2" {
		t.Fatalf("expected the most recent Job outcome recorded despite the pruning failure, got %+v", execution)
	}

	condition := assertDefragCondition(t, got, metav1.ConditionFalse, defragmentationReasonReconciliationFailed)
	if !strings.Contains(condition.Message, "cannot delete the defragmentation Job defrag-ds-uid-1") {
		t.Fatalf("unexpected condition message %q", condition.Message)
	}
}
