// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package controllers

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	k8stypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
	"k8s.io/utils/ptr"
	controllerruntime "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
	"github.com/clastix/kamaji/controllers/utils"
	"github.com/clastix/kamaji/internal/utilities"
)

const (
	defragmentationComponent           = "defrag"
	defragmentationComponentLabel      = "kamaji.clastix.io/component"
	defragmentationDataStoreAnnotation = "kamaji.clastix.io/datastore"
	defragmentationContainerName       = "etcd-defrag"
	defragmentationCredentialsVolume   = "credentials"
	defragmentationCredentialsPath     = "/etc/etcd-defrag"
	defragmentationCAKey               = "ca.crt"
	defragmentationJobNameLabel        = "batch.kubernetes.io/job-name"

	defragmentationReasonScheduled            = "DefragmentationScheduled"
	defragmentationReasonRunning              = "DefragmentationRunning"
	defragmentationReasonSucceeded            = "DefragmentationSucceeded"
	defragmentationReasonFailed               = "DefragmentationFailed"
	defragmentationReasonReconciliationFailed = "ReconciliationFailed"

	// defragmentationJobDeletedError reports a Job deleted while running: etcd-defrag was stopped,
	// and the time it happened is unknown.
	defragmentationJobDeletedError = "JobDeleted: the Job was deleted before completing"
)

// DataStoreDefragmentation schedules the defragmentation of the etcd members backing a DataStore
// with a CronJob running etcd-defrag in the Kamaji namespace, and reports its outcome in the DataStore status.
//
// It's a controller of its own, rather than a part of the DataStore one, since the latter triggers the
// reconciliation of every TenantControlPlane using the DataStore: the CronJob and its Jobs change often,
// while the DataStore status changes only when the defragmentation outcome does.
type DataStoreDefragmentation struct {
	Client client.Client
	// APIReader lists the Pods of a failed defragmentation Job,
	// sparing the manager a cluster-wide Pod informer.
	APIReader       client.Reader
	KamajiNamespace string
}

//+kubebuilder:rbac:groups=kamaji.clastix.io,resources=datastores/finalizers,verbs=update
// The Jobs are cached cluster-wide, since the TenantControlPlane controller watches them too.
//+kubebuilder:rbac:groups=batch,resources=jobs,verbs=get;list;watch;delete

// The CronJobs are cached in the Kamaji namespace only, and the Pods are listed there:
// a Role grants these permissions, created by the Helm chart in its release namespace,
// rather than in the one of the markers, used only to generate its rules.
//+kubebuilder:rbac:groups=batch,resources=cronjobs,verbs=get;list;watch;create;update;patch;delete,namespace=kamaji-system
//+kubebuilder:rbac:groups=core,resources=pods,verbs=list,namespace=kamaji-system

func (r *DataStoreDefragmentation) Reconcile(ctx context.Context, request reconcile.Request) (reconcile.Result, error) {
	logger := log.FromContext(ctx)

	var ds kamajiv1alpha1.DataStore
	if err := r.Client.Get(ctx, request.NamespacedName, &ds); err != nil {
		if apierrors.IsNotFound(err) {
			// The CronJob and the credentials Secret are garbage collected along with the DataStore.
			return reconcile.Result{}, nil
		}

		return reconcile.Result{}, err
	}

	if utils.IsPaused(&ds) {
		logger.Info("paused reconciliation, no further actions")

		return reconcile.Result{}, nil
	}

	status := ds.Status.DeepCopy()

	reconcileErr := r.reconcile(ctx, &ds)
	if reconcileErr != nil {
		logger.Error(reconcileErr, "cannot reconcile the defragmentation")
	}

	setDefragmentationCondition(&ds, reconcileErr)

	if !equality.Semantic.DeepEqual(status, &ds.Status) {
		if err := r.updateStatus(ctx, &ds); err != nil {
			return reconcile.Result{}, errors.Join(reconcileErr, fmt.Errorf("cannot update the DataStore status: %w", err))
		}
	}
	// An invalid CronJob, such as one with a wrong schedule or time zone, cannot be fixed by retrying:
	// the error is reported in the status, and the DataStore change fixing it triggers a new reconciliation.
	if apierrors.IsInvalid(reconcileErr) {
		return reconcile.Result{}, nil
	}

	return reconcile.Result{}, reconcileErr
}

// updateStatus writes the parts of the DataStore status owned by this controller: the defragmentation status and condition.
// The DataStore controller writes the rest of it: on conflict, they're applied again to the latest DataStore,
// read from the API server since the cache can lag behind the write that caused the conflict.
func (r *DataStoreDefragmentation) updateStatus(ctx context.Context, ds *kamajiv1alpha1.DataStore) error {
	defragmentation := ds.Status.Defragmentation.DeepCopy()
	condition := meta.FindStatusCondition(ds.Status.Conditions, kamajiv1alpha1.DataStoreConditionDefragmentationType).DeepCopy()

	latest := ds.DeepCopy()

	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		err := r.Client.Status().Update(ctx, latest)
		if !apierrors.IsConflict(err) {
			return err
		}

		latest = &kamajiv1alpha1.DataStore{}
		if getErr := r.APIReader.Get(ctx, client.ObjectKeyFromObject(ds), latest); getErr != nil {
			// A deleted DataStore has no status left to write.
			return client.IgnoreNotFound(getErr)
		}

		latest.Status.Defragmentation = defragmentation

		if condition != nil {
			meta.SetStatusCondition(&latest.Status.Conditions, *condition)
		} else {
			meta.RemoveStatusCondition(&latest.Status.Conditions, kamajiv1alpha1.DataStoreConditionDefragmentationType)
		}

		return err
	})
}

func (r *DataStoreDefragmentation) reconcile(ctx context.Context, ds *kamajiv1alpha1.DataStore) error {
	if !ds.IsDefragmentationScheduled() {
		ds.Status.Defragmentation = nil

		return r.cleanup(ctx, ds)
	}

	secret, err := r.reconcileCredentials(ctx, ds)
	if err != nil {
		return err
	}

	cronJob, err := r.reconcileCronJob(ctx, ds, secret)
	if err != nil {
		return err
	}

	jobs, err := r.listJobs(ctx, cronJob)
	if err != nil {
		return err
	}
	// The status is reconciled first: it may need the Pods of the most recent Job, never pruned anyway.
	if err = r.reconcileStatus(ctx, ds, cronJob, jobs); err != nil {
		return err
	}

	return r.pruneJobs(ctx, ds, jobs)
}

// cleanup deletes the CronJob, its Jobs, and the credentials Secret of a DataStore no more defragmented.
// They're retrieved from the cache first, to spare the API server a deletion for every reconciliation.
func (r *DataStoreDefragmentation) cleanup(ctx context.Context, ds *kamajiv1alpha1.DataStore) error {
	key := k8stypes.NamespacedName{Namespace: r.KamajiNamespace, Name: defragmentationName(ds)}

	for _, object := range []client.Object{&batchv1.CronJob{}, &corev1.Secret{}} {
		if err := r.Client.Get(ctx, key, object); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}

			return err
		}

		if !metav1.IsControlledBy(object, ds) {
			continue
		}

		if err := r.Client.Delete(ctx, object, client.PropagationPolicy(metav1.DeletePropagationBackground)); client.IgnoreNotFound(err) != nil {
			return fmt.Errorf("cannot delete %s: %w", key.String(), err)
		}
	}

	return nil
}

// reconcileCredentials copies the CA certificate, and the root client certificate of the DataStore,
// to a Secret in the Kamaji namespace mounted by etcd-defrag: the DataStore can either reference
// Secrets in other namespaces, or have the bare content.
func (r *DataStoreDefragmentation) reconcileCredentials(ctx context.Context, ds *kamajiv1alpha1.DataStore) (*corev1.Secret, error) {
	tlsConfig := ds.Spec.TLSConfig
	if tlsConfig == nil || tlsConfig.ClientCertificate == nil {
		return nil, fmt.Errorf("the defragmentation requires the DataStore client certificate")
	}

	ca, err := tlsConfig.CertificateAuthority.Certificate.GetContent(ctx, r.Client)
	if err != nil {
		return nil, fmt.Errorf("cannot retrieve the DataStore CA certificate: %w", err)
	}

	certificate, err := tlsConfig.ClientCertificate.Certificate.GetContent(ctx, r.Client)
	if err != nil {
		return nil, fmt.Errorf("cannot retrieve the DataStore client certificate: %w", err)
	}

	privateKey, err := tlsConfig.ClientCertificate.PrivateKey.GetContent(ctx, r.Client)
	if err != nil {
		return nil, fmt.Errorf("cannot retrieve the DataStore client private key: %w", err)
	}

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      defragmentationName(ds),
			Namespace: r.KamajiNamespace,
		},
	}

	if _, err = utilities.CreateOrUpdateWithConflict(ctx, r.Client, secret, func() error {
		secret.SetLabels(utilities.MergeMaps(secret.GetLabels(), defragmentationLabels()))
		secret.SetAnnotations(utilities.MergeMaps(secret.GetAnnotations(), defragmentationAnnotations(ds)))
		secret.Type = corev1.SecretTypeOpaque
		secret.Data = map[string][]byte{
			defragmentationCAKey:    ca,
			corev1.TLSCertKey:       certificate,
			corev1.TLSPrivateKeyKey: privateKey,
		}

		return controllerutil.SetControllerReference(ds, secret, r.Client.Scheme())
	}); err != nil {
		return nil, fmt.Errorf("cannot reconcile the defragmentation credentials Secret: %w", err)
	}

	return secret, nil
}

func (r *DataStoreDefragmentation) reconcileCronJob(ctx context.Context, ds *kamajiv1alpha1.DataStore, secret *corev1.Secret) (*batchv1.CronJob, error) {
	defragmentation := ds.Spec.Defragmentation

	cronJob := &batchv1.CronJob{
		ObjectMeta: metav1.ObjectMeta{
			Name:      defragmentationName(ds),
			Namespace: r.KamajiNamespace,
		},
	}

	if _, err := utilities.CreateOrUpdateWithConflict(ctx, r.Client, cronJob, func() error {
		cronJob.SetLabels(utilities.MergeMaps(cronJob.GetLabels(), defragmentationLabels()))
		cronJob.SetAnnotations(utilities.MergeMaps(cronJob.GetAnnotations(), defragmentationAnnotations(ds)))

		cronJob.Spec.Schedule = *defragmentation.Schedule
		cronJob.Spec.TimeZone = defragmentation.TimeZone
		// A member being defragmented doesn't serve requests: two defragmentations must never overlap.
		cronJob.Spec.ConcurrencyPolicy = batchv1.ForbidConcurrent
		// The CronJob keeps up to that number of both successful and failed Jobs, so it never deletes
		// one of the most recent Jobs retained, while pruneJobs enforces the limit regardless of their outcome.
		cronJob.Spec.SuccessfulJobsHistoryLimit = new(jobsHistoryLimit(defragmentation))
		cronJob.Spec.FailedJobsHistoryLimit = new(jobsHistoryLimit(defragmentation))

		jobTemplate := &cronJob.Spec.JobTemplate
		jobTemplate.SetLabels(utilities.MergeMaps(jobTemplate.GetLabels(), defragmentationLabels()))
		jobTemplate.SetAnnotations(utilities.MergeMaps(jobTemplate.GetAnnotations(), defragmentationAnnotations(ds)))
		// A failed defragmentation is retried at the next schedule: a single attempt per Job
		// makes its outcome the one of the only Pod, whose output is reported in the status.
		jobTemplate.Spec.BackoffLimit = new(int32(0))
		jobTemplate.Spec.ActiveDeadlineSeconds = defragmentation.ActiveDeadlineSeconds

		podTemplate := &jobTemplate.Spec.Template
		podTemplate.SetLabels(utilities.MergeMaps(podTemplate.GetLabels(), defragmentationLabels()))

		podSpec := &podTemplate.Spec
		podSpec.RestartPolicy = corev1.RestartPolicyNever
		// etcd-defrag doesn't talk to the Kubernetes API server.
		podSpec.AutomountServiceAccountToken = new(false)
		podSpec.ImagePullSecrets = defragmentation.ImagePullSecrets
		podSpec.NodeSelector = defragmentation.NodeSelector
		podSpec.Tolerations = defragmentation.Tolerations
		podSpec.Affinity = defragmentation.Affinity
		podSpec.Volumes = []corev1.Volume{{
			Name: defragmentationCredentialsVolume,
			VolumeSource: corev1.VolumeSource{
				Secret: &corev1.SecretVolumeSource{
					SecretName:  secret.GetName(),
					DefaultMode: new(corev1.SecretVolumeSourceDefaultMode),
				},
			},
		}}

		podSpec.SecurityContext = defragmentation.PodSecurityContext
		if podSpec.SecurityContext == nil {
			podSpec.SecurityContext = &corev1.PodSecurityContext{
				RunAsNonRoot:   new(true),
				SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
			}
		}

		if len(podSpec.Containers) == 0 {
			podSpec.Containers = append(podSpec.Containers, corev1.Container{})
		}
		// Fields are set one by one, rather than replacing the container,
		// to keep the ones defaulted by the API server and avoid an update at every reconciliation.
		container := &podSpec.Containers[0]
		container.Name = defragmentationContainerName
		container.Image = defragmentationImage(defragmentation)
		container.Args = defragmentationArgs(ds)
		// The API server defaults the requests to the limits on Pods only, not on the CronJob template:
		// replacing the resources removes the ones unset in the DataStore without triggering an update at every reconciliation.
		container.Resources = ptr.Deref(defragmentation.Resources, corev1.ResourceRequirements{})
		container.VolumeMounts = []corev1.VolumeMount{{
			Name:      defragmentationCredentialsVolume,
			MountPath: defragmentationCredentialsPath,
			ReadOnly:  true,
		}}
		// etcd-defrag reports errors only on its output: when it fails,
		// its last lines become the termination message reported in the DataStore status.
		container.TerminationMessagePolicy = corev1.TerminationMessageFallbackToLogsOnError

		container.SecurityContext = defragmentation.SecurityContext
		if container.SecurityContext == nil {
			container.SecurityContext = &corev1.SecurityContext{
				AllowPrivilegeEscalation: new(false),
				Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
				ReadOnlyRootFilesystem:   new(true),
			}
		}

		return controllerutil.SetControllerReference(ds, cronJob, r.Client.Scheme())
	}); err != nil {
		return nil, fmt.Errorf("cannot reconcile the defragmentation CronJob: %w", err)
	}

	return cronJob, nil
}

// reconcileStatus reports the CronJob schedule times, and the outcome of its most recent Job.
// The outcome of a finished Job is final: it's not computed again, sparing the listing of its Pods.
func (r *DataStoreDefragmentation) reconcileStatus(ctx context.Context, ds *kamajiv1alpha1.DataStore, cronJob *batchv1.CronJob, jobs []*batchv1.Job) error {
	if ds.Status.Defragmentation == nil {
		ds.Status.Defragmentation = &kamajiv1alpha1.DataStoreDefragmentationStatus{}
	}

	status := ds.Status.Defragmentation
	status.CronJob = client.ObjectKeyFromObject(cronJob).String()
	status.LastScheduleTime = cronJob.Status.LastScheduleTime
	status.LastSuccessfulTime = cronJob.Status.LastSuccessfulTime

	last := status.LastExecution
	// The Job reported can be gone, e.g. deleted by hand to stop a stuck defragmentation, or along with its CronJob:
	// it stays the most recent execution until a more recent Job exists, rather than the most recent Job retained
	// taking its place, and when it was running, it won't ever complete.
	if last != nil && !slices.ContainsFunc(jobs, func(job *batchv1.Job) bool { return job.GetName() == last.JobName }) &&
		(len(jobs) == 0 || !isJobMoreRecent(jobs[0], last)) {
		if last.Result == kamajiv1alpha1.DataStoreDefragmentationRunning {
			last.Result = kamajiv1alpha1.DataStoreDefragmentationFailed
			last.Error = defragmentationJobDeletedError
		}

		return nil
	}

	if len(jobs) == 0 {
		return nil
	}

	job := jobs[0]

	if last != nil && last.JobName == job.GetName() && last.Result != kamajiv1alpha1.DataStoreDefragmentationRunning {
		return nil
	}

	execution, err := r.jobExecution(ctx, job)
	if err != nil {
		return err
	}

	status.LastExecution = execution

	return nil
}

// listJobs returns the Jobs of the CronJob, the most recent first.
func (r *DataStoreDefragmentation) listJobs(ctx context.Context, cronJob *batchv1.CronJob) ([]*batchv1.Job, error) {
	var jobList batchv1.JobList
	if err := r.Client.List(ctx, &jobList, client.InNamespace(cronJob.GetNamespace()), client.MatchingLabels(defragmentationLabels())); err != nil {
		return nil, fmt.Errorf("cannot list the defragmentation Jobs: %w", err)
	}

	jobs := make([]*batchv1.Job, 0, len(jobList.Items))

	for i := range jobList.Items {
		if job := &jobList.Items[i]; metav1.IsControlledBy(job, cronJob) {
			jobs = append(jobs, job)
		}
	}

	slices.SortFunc(jobs, func(a, b *batchv1.Job) int {
		if byTime := b.CreationTimestamp.Compare(a.CreationTimestamp.Time); byTime != 0 {
			return byTime
		}

		return strings.Compare(b.GetName(), a.GetName())
	})

	return jobs, nil
}

// pruneJobs deletes the finished Jobs older than the most recent ones retained, along with their Pods.
// The most recent Job, whose outcome is reported in the status, is always retained, since the limit is at least one.
func (r *DataStoreDefragmentation) pruneJobs(ctx context.Context, ds *kamajiv1alpha1.DataStore, jobs []*batchv1.Job) error {
	limit := int(jobsHistoryLimit(ds.Spec.Defragmentation))
	if len(jobs) <= limit {
		return nil
	}

	var errs []error

	for _, job := range jobs[limit:] {
		if job.GetDeletionTimestamp() != nil || jobFinishedCondition(job) == nil {
			continue
		}

		if err := r.Client.Delete(ctx, job, client.PropagationPolicy(metav1.DeletePropagationBackground)); client.IgnoreNotFound(err) != nil {
			errs = append(errs, fmt.Errorf("cannot delete the defragmentation Job %s: %w", job.GetName(), err))
		}
	}

	return errors.Join(errs...)
}

// isJobMoreRecent returns true when the Job was created after the execution started, hence after the Job of the execution.
// The creation time of a gone Job is unknown: without the execution start time, the Job is assumed to be more recent.
func isJobMoreRecent(job *batchv1.Job, execution *kamajiv1alpha1.DataStoreDefragmentationExecution) bool {
	return execution.StartTime == nil || job.CreationTimestamp.After(execution.StartTime.Time)
}

// jobFinishedCondition returns the condition reporting the completion, or the failure, of the Job, if any.
func jobFinishedCondition(job *batchv1.Job) *batchv1.JobCondition {
	for i := range job.Status.Conditions {
		condition := &job.Status.Conditions[i]

		if condition.Status == corev1.ConditionTrue && (condition.Type == batchv1.JobComplete || condition.Type == batchv1.JobFailed) {
			return condition
		}
	}

	return nil
}

func (r *DataStoreDefragmentation) jobExecution(ctx context.Context, job *batchv1.Job) (*kamajiv1alpha1.DataStoreDefragmentationExecution, error) {
	execution := &kamajiv1alpha1.DataStoreDefragmentationExecution{
		JobName:   job.GetName(),
		Result:    kamajiv1alpha1.DataStoreDefragmentationRunning,
		StartTime: job.Status.StartTime,
	}

	condition := jobFinishedCondition(job)
	if condition == nil {
		return execution, nil
	}

	if condition.Type == batchv1.JobComplete {
		execution.Result = kamajiv1alpha1.DataStoreDefragmentationSucceeded
		execution.CompletionTime = job.Status.CompletionTime

		if execution.CompletionTime == nil {
			execution.CompletionTime = new(condition.LastTransitionTime)
		}

		return execution, nil
	}

	output, err := r.failureOutput(ctx, job)
	if err != nil {
		return nil, err
	}

	execution.Result = kamajiv1alpha1.DataStoreDefragmentationFailed
	execution.CompletionTime = new(condition.LastTransitionTime)
	execution.Error = fmt.Sprintf("%s: %s", condition.Reason, condition.Message)

	if output != "" {
		execution.Error = fmt.Sprintf("%s\n%s", execution.Error, output)
	}

	return execution, nil
}

// failureOutput returns the last lines of the etcd-defrag output of the failed Job,
// copied by the kubelet to the container termination message.
// It's empty when the Pod is gone, e.g. when terminated upon exceeding the Job deadline.
func (r *DataStoreDefragmentation) failureOutput(ctx context.Context, job *batchv1.Job) (string, error) {
	var pods corev1.PodList
	if err := r.APIReader.List(ctx, &pods, client.InNamespace(job.GetNamespace()), client.MatchingLabels{defragmentationJobNameLabel: job.GetName()}); err != nil {
		return "", fmt.Errorf("cannot list the Pods of the defragmentation Job %s: %w", job.GetName(), err)
	}

	for _, pod := range pods.Items {
		if !metav1.IsControlledBy(&pod, job) {
			continue
		}

		for _, status := range pod.Status.ContainerStatuses {
			if status.Name != defragmentationContainerName || status.State.Terminated == nil {
				continue
			}

			if message := strings.TrimSpace(status.State.Terminated.Message); message != "" {
				return message, nil
			}
		}
	}

	return "", nil
}

func setDefragmentationCondition(ds *kamajiv1alpha1.DataStore, reconcileErr error) {
	if !ds.IsDefragmentationScheduled() && reconcileErr == nil {
		meta.RemoveStatusCondition(&ds.Status.Conditions, kamajiv1alpha1.DataStoreConditionDefragmentationType)

		return
	}

	condition := metav1.Condition{
		Type:               kamajiv1alpha1.DataStoreConditionDefragmentationType,
		ObservedGeneration: ds.Generation,
	}

	var execution *kamajiv1alpha1.DataStoreDefragmentationExecution
	if ds.Status.Defragmentation != nil {
		execution = ds.Status.Defragmentation.LastExecution
	}

	switch {
	case reconcileErr != nil:
		condition.Status = metav1.ConditionFalse
		condition.Reason = defragmentationReasonReconciliationFailed
		condition.Message = reconcileErr.Error()
	case execution == nil:
		condition.Status = metav1.ConditionTrue
		condition.Reason = defragmentationReasonScheduled
		condition.Message = fmt.Sprintf("The defragmentation is scheduled with %q.", *ds.Spec.Defragmentation.Schedule)
	case execution.Result == kamajiv1alpha1.DataStoreDefragmentationRunning:
		condition.Status = metav1.ConditionUnknown
		condition.Reason = defragmentationReasonRunning
		condition.Message = fmt.Sprintf("The defragmentation Job %s is running.", execution.JobName)
	case execution.Result == kamajiv1alpha1.DataStoreDefragmentationSucceeded:
		condition.Status = metav1.ConditionTrue
		condition.Reason = defragmentationReasonSucceeded
		condition.Message = fmt.Sprintf("The defragmentation Job %s succeeded.", execution.JobName)
	default:
		condition.Status = metav1.ConditionFalse
		condition.Reason = defragmentationReasonFailed
		condition.Message = fmt.Sprintf("The defragmentation Job %s failed: %s", execution.JobName, execution.Error)
	}

	meta.SetStatusCondition(&ds.Status.Conditions, condition)
}

// defragmentationName is the name of both the CronJob and the credentials Secret:
// the DataStore UID keeps it unique, and short enough for the CronJob Jobs.
func defragmentationName(ds *kamajiv1alpha1.DataStore) string {
	return fmt.Sprintf("defrag-%s", ds.GetUID())
}

func defragmentationLabels() map[string]string {
	return map[string]string{defragmentationComponentLabel: defragmentationComponent}
}

// defragmentationAnnotations reference the DataStore with an annotation, rather than a label,
// since a DataStore name can exceed the label value length.
func defragmentationAnnotations(ds *kamajiv1alpha1.DataStore) map[string]string {
	return map[string]string{defragmentationDataStoreAnnotation: ds.GetName()}
}

func jobsHistoryLimit(defragmentation *kamajiv1alpha1.DataStoreDefragmentation) int32 {
	return ptr.Deref(defragmentation.JobsHistoryLimit, kamajiv1alpha1.DataStoreDefragmentationDefaultJobsHistoryLimit)
}

// quotaBackendBytes returns the storage quota in bytes: the API validates it as a positive whole number, fitting an int64.
func quotaBackendBytes(defragmentation *kamajiv1alpha1.DataStoreDefragmentation) int64 {
	quota := defragmentation.QuotaBackendBytes
	if quota == nil {
		quota = new(resource.MustParse(kamajiv1alpha1.DataStoreDefragmentationDefaultQuotaBackendBytes))
	}

	return quota.Value()
}

func defragmentationImage(defragmentation *kamajiv1alpha1.DataStoreDefragmentation) string {
	if defragmentation.Image == "" {
		return kamajiv1alpha1.DataStoreDefragmentationDefaultImage
	}

	return defragmentation.Image
}

// defragmentationArgs connects etcd-defrag to the DataStore endpoints with its root client certificate:
// the etcd members to defragment are discovered from the cluster member list.
func defragmentationArgs(ds *kamajiv1alpha1.DataStore) []string {
	endpoints := make([]string, 0, len(ds.Spec.Endpoints))
	for _, endpoint := range ds.Spec.Endpoints {
		endpoints = append(endpoints, "https://"+endpoint)
	}

	args := []string{
		"--endpoints=" + strings.Join(endpoints, ","),
		"--cluster",
		"--cacert=" + path.Join(defragmentationCredentialsPath, defragmentationCAKey),
		"--cert=" + path.Join(defragmentationCredentialsPath, corev1.TLSCertKey),
		"--key=" + path.Join(defragmentationCredentialsPath, corev1.TLSPrivateKeyKey),
		// The etcd cluster is expected to compact itself, as kamaji-etcd does with its periodic auto-compaction:
		// etcd-defrag would compact up to the latest revision instead, dropping the history watchers rely on.
		"--compaction=false",
		// The server keeps defragmenting a member even when etcd-defrag gives up on it:
		// moving to the next one could leave the cluster without quorum.
		"--continue-on-error=false",
		// etcd-defrag doesn't retrieve the storage quota from etcd, and would assume its 2GiB default.
		fmt.Sprintf("--etcd-storage-quota-bytes=%d", quotaBackendBytes(ds.Spec.Defragmentation)),
	}

	defragmentation := ds.Spec.Defragmentation

	if defragmentation.Rule != "" {
		// Arguments aren't interpreted by a shell: the rule needs no quoting.
		args = append(args, "--defrag-rule="+defragmentation.Rule)
	}

	return append(args, defragmentation.ExtraArgs...)
}

func (r *DataStoreDefragmentation) isDefragmentationObject(object client.Object) bool {
	return object.GetNamespace() == r.KamajiNamespace && object.GetLabels()[defragmentationComponentLabel] == defragmentationComponent
}

func (r *DataStoreDefragmentation) SetupWithManager(mgr controllerruntime.Manager) error {
	enqueueDataStore := handler.EnqueueRequestsFromMapFunc(func(_ context.Context, object client.Object) []reconcile.Request {
		name, ok := object.GetAnnotations()[defragmentationDataStoreAnnotation]
		if !ok {
			return nil
		}

		return []reconcile.Request{{NamespacedName: k8stypes.NamespacedName{Name: name}}}
	})

	return controllerruntime.NewControllerManagedBy(mgr).
		Named("datastore-defragmentation").
		For(&kamajiv1alpha1.DataStore{}).
		Owns(&batchv1.CronJob{}).
		Owns(&corev1.Secret{}).
		Watches(&batchv1.Job{}, enqueueDataStore, builder.WithPredicates(predicate.NewPredicateFuncs(r.isDefragmentationObject))).
		// Keeping the credentials Secret in sync with the rotation of the DataStore certificates.
		Watches(&corev1.Secret{}, handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, object client.Object) []reconcile.Request {
			var dsList kamajiv1alpha1.DataStoreList
			if err := r.Client.List(ctx, &dsList, client.MatchingFieldsSelector{Selector: fields.OneTermEqualSelector(kamajiv1alpha1.DatastoreUsedSecretNamespacedNameKey, fmt.Sprintf("%s/%s", object.GetNamespace(), object.GetName()))}); err != nil {
				return nil
			}

			requests := make([]reconcile.Request, 0, len(dsList.Items))

			for _, ds := range dsList.Items {
				if ds.IsDefragmentationScheduled() {
					requests = append(requests, reconcile.Request{NamespacedName: k8stypes.NamespacedName{Name: ds.GetName()}})
				}
			}

			return requests
		})).
		Complete(r)
}
