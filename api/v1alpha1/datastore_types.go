// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

//+kubebuilder:validation:Enum=etcd;MySQL;PostgreSQL;NATS
//+kubebuilder:validation:XValidation:rule="self == oldSelf",message="Datastore driver is immutable"

type Driver string

var (
	EtcdDriver           Driver = "etcd"
	KineMySQLDriver      Driver = "MySQL"
	KinePostgreSQLDriver Driver = "PostgreSQL"
	KineNatsDriver       Driver = "NATS"
)

//+kubebuilder:validation:MinItems=1
//+kubebuilder:validation:MaxItems=64
//+kubebuilder:validation:items:MaxLength=256
//+kubebuilder:validation:XValidation:rule="self.all(e, e.startsWith('[') || e.split(':').size() <= 2)",message="an IPv6 endpoint address must be bracketed, e.g. [2001:db8::1]:2379"

type Endpoints []string

// DataStoreSpec defines the desired state of DataStore.
// +kubebuilder:validation:XValidation:rule="(self.driver == \"etcd\") ? (self.tlsConfig != null && (has(self.tlsConfig.certificateAuthority.privateKey.secretReference) || has(self.tlsConfig.certificateAuthority.privateKey.content))) : true", message="certificateAuthority privateKey must have secretReference or content when driver is etcd"
// +kubebuilder:validation:XValidation:rule="(self.driver == \"etcd\") ? (self.tlsConfig != null && (has(self.tlsConfig.clientCertificate.certificate.secretReference) || has(self.tlsConfig.clientCertificate.certificate.content))) : true", message="clientCertificate must have secretReference or content when driver is etcd"
// +kubebuilder:validation:XValidation:rule="(self.driver == \"etcd\") ? (self.tlsConfig != null && (has(self.tlsConfig.clientCertificate.privateKey.secretReference) || has(self.tlsConfig.clientCertificate.privateKey.content))) : true", message="clientCertificate privateKey must have secretReference or content when driver is etcd"
// +kubebuilder:validation:XValidation:rule="(self.driver != \"etcd\" && has(self.tlsConfig) && has(self.tlsConfig.clientCertificate)) ? (((has(self.tlsConfig.clientCertificate.certificate.secretReference) || has(self.tlsConfig.clientCertificate.certificate.content)))) : true", message="When driver is not etcd and tlsConfig exists, clientCertificate must be null or contain valid content"
// +kubebuilder:validation:XValidation:rule="(self.driver != \"etcd\" && has(self.basicAuth)) ? ((has(self.basicAuth.username.secretReference) || has(self.basicAuth.username.content))) : true", message="When driver is not etcd and basicAuth exists, username must have secretReference or content"
// +kubebuilder:validation:XValidation:rule="(self.driver != \"etcd\" && has(self.basicAuth)) ? ((has(self.basicAuth.password.secretReference) || has(self.basicAuth.password.content))) : true", message="When driver is not etcd and basicAuth exists, password must have secretReference or content"
// +kubebuilder:validation:XValidation:rule="(self.driver != \"etcd\") ? (has(self.tlsConfig) || has(self.basicAuth)) : true", message="When driver is not etcd, either tlsConfig or basicAuth must be provided"
// +kubebuilder:validation:XValidation:rule="oldSelf == null || self.driver == oldSelf.driver", message="driver is immutable and cannot be changed after creation"
// +kubebuilder:validation:XValidation:rule="!has(self.exclusive) || !self.exclusive || self.driver == \"etcd\"", message="exclusive is supported only with the etcd driver"
// +kubebuilder:validation:XValidation:rule="oldSelf == null || (has(self.exclusive) && self.exclusive) == (has(oldSelf.exclusive) && oldSelf.exclusive)", message="exclusive is immutable and cannot be changed after creation"
// +kubebuilder:validation:XValidation:rule="!has(self.defragmentation) || self.driver == \"etcd\"", message="defragmentation is supported only with the etcd driver"
type DataStoreSpec struct {
	// The driver to use to connect to the shared datastore.
	Driver Driver `json:"driver"`
	// List of the endpoints to connect to the shared datastore.
	// No need for protocol, just bare IP/FQDN and port.
	Endpoints Endpoints `json:"endpoints"`
	// In case of authentication enabled for the given data store, specifies the username and password pair.
	// This value is optional.
	BasicAuth *BasicAuth `json:"basicAuth,omitempty"`
	// Defines the TLS/SSL configuration required to connect to the data store in a secure way.
	// This value is optional.
	TLSConfig *TLSConfig `json:"tlsConfig,omitempty"`
	// Defines how the Job migrating a Tenant Control Plane to this data store is scheduled.
	// This value is optional.
	Migration *DataStoreMigration `json:"migration,omitempty"`
	// Exclusive dedicates the data store to a single Tenant Control Plane, supported only with the etcd driver.
	// The tenant's etcd user is granted the root role, and Kamaji no longer forces
	// --etcd-compaction-interval=0, so the kube-apiserver compacts etcd itself
	// (5m by default, overridable with the API server extra args).
	// A second Tenant Control Plane referencing an exclusive data store fails to reconcile.
	// This value is immutable.
	Exclusive bool `json:"exclusive,omitempty"`
	// Defragmentation schedules the periodic defragmentation of every etcd member backing the data store,
	// supported only with the etcd driver.
	// This value is optional.
	Defragmentation *DataStoreDefragmentation `json:"defragmentation,omitempty"`
}

// DataStoreDefragmentation contains the settings of the CronJob defragmenting the etcd members backing the data store
// with etcd-defrag (https://github.com/ahrtr/etcd-defrag).
//
// etcd grants defragmentation only to a user with the root role: the CronJob connects with the data store
// client certificate, which must be issued for the root user, as the one generated by kamaji-etcd is.
// etcd-defrag discovers every member from the cluster member list, checks they're all healthy,
// and defragments them one at a time, the leader last.
// Kamaji runs it with --compaction=false, since the etcd cluster is expected to compact itself,
// and with --continue-on-error=false, to stop at the first member failing.
type DataStoreDefragmentation struct {
	// Schedule of the defragmentation in Cron format, e.g. "0 3 * * 0" for every Sunday at 03:00.
	// More info: https://kubernetes.io/docs/concepts/workloads/controllers/cron-jobs/#schedule-syntax
	// When unset, no defragmentation is scheduled, and the existing CronJob, if any, is deleted.
	// +kubebuilder:validation:MinLength=1
	// +optional
	Schedule *string `json:"schedule,omitempty"`
	// TimeZone of the schedule, as a name of the tz database, e.g. "Etc/UTC".
	// When unset, the schedule follows the time zone of the kube-controller-manager.
	// +kubebuilder:validation:MinLength=1
	// +optional
	TimeZone *string `json:"timeZone,omitempty"`
	// Image of etcd-defrag run by the defragmentation Job.
	// +kubebuilder:default="ghcr.io/ahrtr/etcd-defrag:v0.48.0"
	// +kubebuilder:validation:MinLength=1
	// +optional
	Image string `json:"image,omitempty"`
	// ImagePullSecrets is the list of Secrets used to pull the etcd-defrag image.
	// The defragmentation Job runs in the Kamaji namespace, where these Secrets must exist.
	// More info: https://kubernetes.io/docs/concepts/containers/images#specifying-imagepullsecrets-on-a-pod
	// +optional
	ImagePullSecrets []corev1.LocalObjectReference `json:"imagePullSecrets,omitempty"`
	// ActiveDeadlineSeconds is the duration in seconds a defragmentation Job can be active,
	// pending included, before being terminated and reported as failed:
	// since a defragmentation never overlaps the previous one, a stuck Job would block the next ones.
	// +kubebuilder:default=3600
	// +kubebuilder:validation:Minimum=1
	// +optional
	ActiveDeadlineSeconds *int64 `json:"activeDeadlineSeconds,omitempty"`
	// JobsHistoryLimit is the number of the most recent defragmentation Jobs retained, regardless of their outcome:
	// Kamaji deletes the older ones, along with their Pods. A running Job is never deleted.
	// +kubebuilder:default=10
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=100
	// +optional
	JobsHistoryLimit *int32 `json:"jobsHistoryLimit,omitempty"`
	// Rule is the boolean expression evaluated for each etcd member, deciding whether it must be defragmented:
	// a member evaluating it to false is skipped. When unset, every member is defragmented.
	// It supports the arithmetic (+ - * / %), comparison (== != < > <= >=), and logical (&& || !) operators,
	// parentheses, decimal numbers, and the following variables:
	//   - dbSize: the physically allocated size of the member database, in bytes;
	//   - dbSizeInUse: the logically used size of the member database, in bytes;
	//   - dbSizeFree: the size of the member database not in use, in bytes, defined as dbSize - dbSizeInUse;
	//   - dbQuota: the storage quota, in bytes, as set by quotaBackendBytes;
	//   - dbQuotaUsage: the ratio of the storage quota in use, defined as dbSize/dbQuota.
	// E.g. "dbQuotaUsage > 0.8 || dbSizeFree > 200*1024*1024" defragments a member when its database exceeds
	// 80% of the quota, or when at least 200MiB can be reclaimed.
	// More info: https://github.com/ahrtr/etcd-defrag#defragmentation-rule
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=512
	// +kubebuilder:validation:XValidation:rule="self.matches('^[-A-Za-z0-9_.+*/%=!<>&|() ]+$')",message="the rule can contain only variables, decimal numbers, operators, parentheses, and spaces"
	// +kubebuilder:validation:XValidation:rule="self.findAll('[A-Za-z_][A-Za-z0-9_]*').all(v, v in ['dbSize', 'dbSizeInUse', 'dbSizeFree', 'dbQuota', 'dbQuotaUsage'])",message="the rule can use only the dbSize, dbSizeInUse, dbSizeFree, dbQuota, and dbQuotaUsage variables"
	// +optional
	Rule string `json:"rule,omitempty"`
	// QuotaBackendBytes is the storage quota of the etcd members, matching their --quota-backend-bytes flag:
	// 8Gi by default, as set by kamaji-etcd. etcd-defrag doesn't retrieve it from etcd, and requires it to evaluate
	// the dbQuota and dbQuotaUsage variables of the rule.
	// +kubebuilder:default="8Gi"
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:XValidation:rule="quantity(string(self)).isInteger() && quantity(string(self)).asInteger() > 0",message="quotaBackendBytes must be a positive whole number of bytes, e.g. 8Gi"
	QuotaBackendBytes *resource.Quantity `json:"quotaBackendBytes"`
	// ExtraArgs are appended to the etcd-defrag arguments managed by Kamaji, e.g. --command-timeout for large
	// databases, or --move-leader. Since the last occurrence of a flag wins,
	// they can override the arguments managed by Kamaji, except --endpoints, whose values are appended.
	// More info: https://github.com/ahrtr/etcd-defrag#usage
	// +optional
	ExtraArgs []string `json:"extraArgs,omitempty"`
	// Resources of the etcd-defrag container: etcd-defrag only drives the defragmentation,
	// carried out by every etcd member on its own.
	// When unset, the container declares no requests or limits.
	// Resource claims aren't supported, since the defragmentation Job pod declares none.
	// More info: https://kubernetes.io/docs/concepts/configuration/manage-resources-containers/
	// +kubebuilder:validation:XValidation:rule="!has(self.claims)",message="resource claims are not supported by the defragmentation Job pod"
	// +optional
	Resources *corev1.ResourceRequirements `json:"resources,omitempty"`
	// NodeSelector is a selector which must be true for the defragmentation Job pod to fit on a node.
	// Selector which must match a node's labels for the pod to be scheduled on that node.
	// More info: https://kubernetes.io/docs/concepts/assign-pod-node/
	NodeSelector map[string]string `json:"nodeSelector,omitempty"`
	// If specified, the defragmentation Job pod's tolerations.
	// More info: https://kubernetes.io/docs/concepts/scheduling-eviction/taint-and-toleration/
	Tolerations []corev1.Toleration `json:"tolerations,omitempty"`
	// If specified, the defragmentation Job pod's scheduling constraints.
	// More info: https://kubernetes.io/docs/tasks/configure-pod-container/assign-pods-nodes-using-node-affinity/
	Affinity *corev1.Affinity `json:"affinity,omitempty"`
	// PodSecurityContext allows to specify the security context for the defragmentation Job pod.
	// If unset, the pod runs as non-root with the RuntimeDefault seccomp profile.
	PodSecurityContext *corev1.PodSecurityContext `json:"podSecurityContext,omitempty"`
	// SecurityContext allows to specify the security context for the defrag container.
	// If unset, privilege escalation is disallowed and all the capabilities are dropped.
	SecurityContext *corev1.SecurityContext `json:"securityContext,omitempty"`
}

// DataStoreMigration contains the settings of the Job migrating a Tenant Control Plane to this data store.
type DataStoreMigration struct {
	// NodeSelector is a selector which must be true for the migration Job pod to fit on a node.
	// Selector which must match a node's labels for the pod to be scheduled on that node.
	// More info: https://kubernetes.io/docs/concepts/configuration/assign-pod-node/
	NodeSelector map[string]string `json:"nodeSelector,omitempty"`
	// If specified, the migration Job pod's tolerations.
	// More info: https://kubernetes.io/docs/concepts/scheduling-eviction/taint-and-toleration/
	Tolerations []corev1.Toleration `json:"tolerations,omitempty"`
	// If specified, the migration Job pod's scheduling constraints.
	// More info: https://kubernetes.io/docs/tasks/configure-pod-container/assign-pods-nodes-using-node-affinity/
	Affinity *corev1.Affinity `json:"affinity,omitempty"`
	// PodSecurityContext allows to specify the security context for the migration Job pod.
	// If unset, the pod runs as non-root with the RuntimeDefault seccomp profile.
	PodSecurityContext *corev1.PodSecurityContext `json:"podSecurityContext,omitempty"`
	// SecurityContext allows to specify the security context for the migrate container.
	// If unset, privilege escalation is disallowed and all the capabilities are dropped.
	SecurityContext *corev1.SecurityContext `json:"securityContext,omitempty"`
}

// TLSConfig contains the information used to connect to the data store using a secured connection.
type TLSConfig struct {
	// Retrieve the Certificate Authority certificate and private key, such as bare content of the file, or a SecretReference.
	// The key reference is required since etcd authentication is based on certificates, and Kamaji is responsible in creating this.
	CertificateAuthority CertKeyPair `json:"certificateAuthority"`
	// Specifies the SSL/TLS key and private key pair used to connect to the data store.
	ClientCertificate *ClientCertificate `json:"clientCertificate,omitempty"`
}

type ClientCertificate struct {
	Certificate ContentRef `json:"certificate"`
	PrivateKey  ContentRef `json:"privateKey"`
}

type CertKeyPair struct {
	Certificate ContentRef  `json:"certificate"`
	PrivateKey  *ContentRef `json:"privateKey,omitempty"`
}

// BasicAuth contains the required information to perform the connection using user credentials to the data store.
type BasicAuth struct {
	Username ContentRef `json:"username"`
	Password ContentRef `json:"password"`
}

type ContentRef struct {
	// Bare content of the file, base64 encoded.
	// It has precedence over the SecretReference value.
	Content   []byte           `json:"content,omitempty"`
	SecretRef *SecretReference `json:"secretReference,omitempty"`
}

// +kubebuilder:validation:MinLength=1
type secretReferKeyPath string

type SecretReference struct {
	corev1.SecretReference `json:",inline"`
	// Name of the key for the given Secret reference where the content is stored.
	// This value is mandatory.
	KeyPath secretReferKeyPath `json:"keyPath"`
}

const (
	DataStoreTCPFinalizer = "kamaji.clastix.io/TenantControlPlane"

	DataStoreConditionValidType           = "kamaji.clastix.io/DataStoreValidation"
	DataStoreConditionAllowedDeletionType = "kamaji.clastix.io/DataStoreAllowedDeletion"
	// DataStoreConditionDefragmentationType reports the scheduled defragmentation:
	// it's false when its CronJob cannot be reconciled, or when its last execution failed.
	DataStoreConditionDefragmentationType = "kamaji.clastix.io/DataStoreDefragmentation"
)

// DataStoreDefragmentationDefaultImage is the etcd-defrag image used when none is specified:
// it must match the default of DataStoreDefragmentation.Image.
const DataStoreDefragmentationDefaultImage = "ghcr.io/ahrtr/etcd-defrag:v0.48.0"

// DataStoreDefragmentationDefaultJobsHistoryLimit is the number of defragmentation Jobs retained when none is specified:
// it must match the default of DataStoreDefragmentation.JobsHistoryLimit.
const DataStoreDefragmentationDefaultJobsHistoryLimit int32 = 10

// DataStoreDefragmentationDefaultQuotaBackendBytes is the etcd storage quota used when none is specified, as set by kamaji-etcd:
// it must match the default of DataStoreDefragmentation.QuotaBackendBytes.
const DataStoreDefragmentationDefaultQuotaBackendBytes = "8Gi"

// DataStoreDefragmentationResult is the outcome of a defragmentation Job.
// +kubebuilder:validation:Enum=Running;Succeeded;Failed
type DataStoreDefragmentationResult string

const (
	DataStoreDefragmentationRunning   DataStoreDefragmentationResult = "Running"
	DataStoreDefragmentationSucceeded DataStoreDefragmentationResult = "Succeeded"
	DataStoreDefragmentationFailed    DataStoreDefragmentationResult = "Failed"
)

// DataStoreDefragmentationStatus reports the scheduled defragmentation of the etcd members backing the data store.
type DataStoreDefragmentationStatus struct {
	// CronJob is the namespaced name of the CronJob scheduling the defragmentation.
	CronJob string `json:"cronJob,omitempty"`
	// LastScheduleTime is the last time a defragmentation Job was scheduled.
	LastScheduleTime *metav1.Time `json:"lastScheduleTime,omitempty"`
	// LastSuccessfulTime is the last time a defragmentation Job completed successfully.
	LastSuccessfulTime *metav1.Time `json:"lastSuccessfulTime,omitempty"`
	// LastExecution reports the outcome of the most recent defragmentation Job.
	LastExecution *DataStoreDefragmentationExecution `json:"lastExecution,omitempty"`
}

// DataStoreDefragmentationExecution reports the outcome of a defragmentation Job.
type DataStoreDefragmentationExecution struct {
	// JobName is the name of the defragmentation Job.
	JobName string `json:"jobName"`
	// Result of the defragmentation Job.
	Result DataStoreDefragmentationResult `json:"result"`
	// StartTime is the time the defragmentation started.
	StartTime *metav1.Time `json:"startTime,omitempty"`
	// CompletionTime is the time the defragmentation ended, either successfully or not.
	// It's unset when the Job was deleted before completing, since that time is unknown.
	CompletionTime *metav1.Time `json:"completionTime,omitempty"`
	// Error reports why the defragmentation failed: the Job failure reason,
	// followed by the last lines of the etcd-defrag output, when available.
	// The JobDeleted reason reports a Job deleted before completing, e.g. by hand.
	Error string `json:"error,omitempty"`
}

// DataStoreClaim references the Tenant Control Plane holding a single-tenant data store.
type DataStoreClaim struct {
	// Namespace of the Tenant Control Plane.
	Namespace string `json:"namespace"`
	// Name of the Tenant Control Plane.
	Name string `json:"name"`
}

// IsHeldBy returns true if the claim belongs to the given Tenant Control Plane.
func (in *DataStoreClaim) IsHeldBy(tcp *TenantControlPlane) bool {
	return in != nil && in.Namespace == tcp.GetNamespace() && in.Name == tcp.GetName()
}

// DataStoreStatus defines the observed state of DataStore.
type DataStoreStatus struct {
	// ObservedGeneration represents the .metadata.generation that was last reconciled.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// List of the Tenant Control Planes, namespaced named, using this data store.
	UsedBy []string `json:"usedBy,omitempty"`
	// ClaimedBy is the only Tenant Control Plane allowed to use this data store:
	// it's set for exclusive and NATS data stores, and released once that Tenant Control Plane has been deleted.
	// +optional
	ClaimedBy *DataStoreClaim `json:"claimedBy,omitempty"`
	// Conditions contains the validation conditions for the given Datastore.
	Conditions []metav1.Condition `json:"conditions,omitempty"`
	// Ready returns if the DataStore is accepted and ready to get used:
	// Kamaji will ensure certificates are available, or correctly referenced.
	Ready bool `json:"ready"`
	// Defragmentation reports the scheduled defragmentation of the etcd members backing the data store.
	Defragmentation *DataStoreDefragmentationStatus `json:"defragmentation,omitempty"`
}

//+kubebuilder:object:root=true
//+kubebuilder:subresource:status
//+kubebuilder:resource:scope=Cluster
//+kubebuilder:printcolumn:name="Driver",type="string",JSONPath=".spec.driver",description="Kamaji data store driver"
//+kubebuilder:printcolumn:name="Ready",type="boolean",JSONPath=".status.ready",description="DataStore validated and ready for use"
//+kubebuilder:printcolumn:name="Claimed By",type="string",JSONPath=".status.claimedBy.name",description="Tenant Control Plane holding the exclusive, or NATS, data store",priority=1
//+kubebuilder:printcolumn:name="Defragmentation",type="string",JSONPath=".status.defragmentation.lastExecution.result",description="Result of the last etcd defragmentation",priority=1
//+kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp",description="Age"
//+kubebuilder:metadata:annotations={"cert-manager.io/inject-ca-from=kamaji-system/kamaji-serving-cert"}

// DataStore is the Schema for the datastores API.
type DataStore struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   DataStoreSpec   `json:"spec,omitempty"`
	Status DataStoreStatus `json:"status,omitempty"`
}

// IsSingleTenant returns true if only one Tenant Control Plane at a time can use the DataStore.
func (in *DataStore) IsSingleTenant() bool {
	// TODO(prometherion): remove the NATS case after multi-tenancy is implemented for NATS.
	return in.Spec.Exclusive || in.Spec.Driver == KineNatsDriver
}

//+kubebuilder:object:root=true

// DataStoreList contains a list of DataStore.
type DataStoreList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []DataStore `json:"items"`
}
