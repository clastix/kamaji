// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

// NetworkProfileSpec defines the desired state of NetworkProfile.
type NetworkProfileSpec struct {
	// LoadBalancerSourceRanges restricts the IP ranges that can access
	// the LoadBalancer type Service. This field defines a list of IP
	// address ranges (in CIDR format) that are allowed to access the service.
	// If left empty, the service will allow traffic from all IP ranges (0.0.0.0/0).
	// This feature is useful for restricting access to API servers or services
	// to specific networks for security purposes.
	// Example: {"192.168.1.0/24", "10.0.0.0/8"}
	//+kubebuilder:validation:MaxItems=16
	//+kubebuilder:validation:XValidation:rule="self.all(r, isCIDR(r))",message="all LoadBalancer source range entries must be valid CIDR"
	LoadBalancerSourceRanges []string `json:"loadBalancerSourceRanges,omitempty"`
	// Specify the LoadBalancer class in case of multiple load balancer implementations.
	// Field supported only for Tenant Control Plane instances exposed using a LoadBalancer Service.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="LoadBalancerClass is immutable"
	LoadBalancerClass *string `json:"loadBalancerClass,omitempty"`
	// Address where API server will be exposed.
	// In the case of LoadBalancer Service, this can be empty in order to use the exposed IP provided by the cloud controller manager.
	Address string `json:"address,omitempty"`
	// AdvertiseAddress is the IP address advertised to tenant-side consumers (workers, konnectivity).
	// It is passed to the API server's --advertise-address flag and used for the kubeadm
	// ControlPlaneEndpoint, cluster-info, and admin.conf; when set, the management address is used
	// for CAPI and status reporting. Both addresses are included in the API server certificate SANs.
	//
	// This must be an IP address, not a DNS name: --advertise-address and the in-tenant "kubernetes"
	// Service endpoints only accept IPs. To expose the control plane under a hostname, point a DNS
	// record at a stable VIP and add the hostname to networkProfile.certSANs; for L7/hostname exposure
	// see spec.controlPlane.ingress / spec.controlPlane.gateway (mind the TLS-passthrough caveats for
	// client-certificate authentication).
	//+kubebuilder:validation:XValidation:rule="self == '' || isIP(self)",message="advertiseAddress must be a valid IP address"
	AdvertiseAddress string `json:"advertiseAddress,omitempty"`
	// The default domain name used for DNS resolution within the cluster.
	//+kubebuilder:default="cluster.local"
	//+kubebuilder:validation:XValidation:rule="self == oldSelf",message="changing the cluster domain is not supported"
	//+kubebuilder:validation:Pattern=.*\..*
	ClusterDomain string `json:"clusterDomain,omitempty"`
	// AllowAddressAsExternalIP will include tenantControlPlane.Spec.NetworkProfile.Address in the section of
	// ExternalIPs of the Kubernetes Service (only ClusterIP or NodePort)
	AllowAddressAsExternalIP bool `json:"allowAddressAsExternalIP,omitempty"`
	// Port where API server will be exposed
	//+kubebuilder:default=6443
	Port int32 `json:"port,omitempty"`
	// CertSANs sets extra Subject Alternative Names (SANs) for the API Server signing certificate.
	// Use this field to add additional hostnames when exposing the Tenant Control Plane with third solutions.
	CertSANs []string `json:"certSANs,omitempty"`
	// CIDR for Kubernetes Services: if empty, defaulted to 10.96.0.0/16.
	//
	// Deprecated: use ServiceCIDRs instead.
	//+kubebuilder:default="10.96.0.0/16"
	//+kubebuilder:validation:Optional
	//+kubebuilder:validation:XValidation:rule="self == '' || isCIDR(self)",message="serviceCidr must be empty or a valid CIDR"
	ServiceCIDR string `json:"serviceCidr,omitempty"`
	// Service CIDRs for Kubernetes Services.
	// Supports single-stack and dual-stack configurations.
	// When specified, this field takes precedence over ServiceCIDR.
	// +kubebuilder:validation:Optional
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=2
	// +kubebuilder:validation:XValidation:rule="self.all(x, isCIDR(x))",message="all serviceCidrs entries must be valid CIDRs"
	// +kubebuilder:validation:XValidation:rule="size(self) < 2 || cidr(self[0]).ip().family() != cidr(self[1]).ip().family()",message="serviceCidrs must not contain two CIDRs of the same IP family"
	ServiceCIDRs []string `json:"serviceCidrs,omitempty"`
	// CIDR for Kubernetes Pods: if empty, defaulted to 10.244.0.0/16.
	//
	// Deprecated: use PodCIDRs instead.
	//+kubebuilder:default="10.244.0.0/16"
	//+kubebuilder:validation:Optional
	//+kubebuilder:validation:XValidation:rule="self == '' || isCIDR(self)",message="podCidr must be empty or a valid CIDR"
	PodCIDR string `json:"podCidr,omitempty"`
	// PodCIDRs defines one or more CIDRs for Kubernetes Pods.
	// Supports single-stack and dual-stack configurations.
	// When specified, this field takes precedence over PodCIDR.
	// +kubebuilder:validation:Optional
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=2
	// +kubebuilder:validation:XValidation:rule="self.all(x, isCIDR(x))",message="all podCidrs entries must be valid CIDRs"
	// +kubebuilder:validation:XValidation:rule="size(self) < 2 || cidr(self[0]).ip().family() != cidr(self[1]).ip().family()",message="podCidrs must not contain two CIDRs of the same IP family"
	PodCIDRs []string `json:"podCidrs,omitempty"`
	// The DNS Service for internal resolution, it must match the Service CIDR.
	// In case of an empty value, it is automatically computed according to the Service CIDR, e.g.:
	// Service CIDR 10.96.0.0/16, the resulting DNS Service IP will be 10.96.0.10 for IPv4,
	// for IPv6 from the CIDR 2001:db8:abcd::/64 the resulting DNS Service IP will be 2001:db8:abcd::10.
	//+kubebuilder:validation:MaxItems=8
	//+kubebuilder:validation:Optional
	DNSServiceIPs []string `json:"dnsServiceIPs,omitempty"`
}

// +kubebuilder:validation:Enum=Hostname;InternalIP;ExternalIP;InternalDNS;ExternalDNS
type KubeletPreferredAddressType string

const (
	NodeHostName    KubeletPreferredAddressType = "Hostname"
	NodeInternalIP  KubeletPreferredAddressType = "InternalIP"
	NodeExternalIP  KubeletPreferredAddressType = "ExternalIP"
	NodeInternalDNS KubeletPreferredAddressType = "InternalDNS"
	NodeExternalDNS KubeletPreferredAddressType = "ExternalDNS"
)

type KubeletSpec struct {
	// ConfigurationJSONPatches contains the RFC 6902 JSON patches to customise the kubeadm generate configuration,
	// useful to customise and mangling the configuration according to your needs;
	// e.g.: configuring the cgroup driver used by Kubelet is possible via the following patch:
	//
	// [{"op": "replace", "path": "/cgroupDriver", "value": "systemd"}]
	ConfigurationJSONPatches JSONPatches `json:"configurationJSONPatches,omitempty"`
	// Ordered list of the preferred NodeAddressTypes to use for kubelet connections.
	// Default to InternalIP, ExternalIP, Hostname.
	//+kubebuilder:default={"InternalIP","ExternalIP","Hostname"}
	//+kubebuilder:validation:MinItems=1
	//+kubebuilder:validation:MaxItems=5
	//+kubebuilder:validation:XValidation:rule="self.all(x, self.exists_one(y, y == x))",message="preferredAddressTypes entries must be unique"
	//+listType=atomic
	PreferredAddressTypes []KubeletPreferredAddressType `json:"preferredAddressTypes,omitempty"`
	// CGroupFS defines the cgroup driver for Kubelet
	// https://kubernetes.io/docs/tasks/administer-cluster/kubeadm/configure-cgroup-driver/
	//
	// Deprecated: use ConfigurationJSONPatches.
	CGroupFS CGroupDriver `json:"cgroupfs,omitempty"`
}

// KubernetesSpec defines the desired state of Kubernetes.
type KubernetesSpec struct {
	// Kubernetes Version for the tenant control plane
	Version string      `json:"version"`
	Kubelet KubeletSpec `json:"kubelet"`

	// List of enabled Admission Controllers for the Tenant cluster.
	// Full reference available here: https://kubernetes.io/docs/reference/access-authn-authz/admission-controllers
	//+kubebuilder:default=CertificateApproval;CertificateSigning;CertificateSubjectRestriction;DefaultIngressClass;DefaultStorageClass;DefaultTolerationSeconds;LimitRanger;MutatingAdmissionWebhook;NamespaceLifecycle;PersistentVolumeClaimResize;Priority;ResourceQuota;RuntimeClass;ServiceAccount;StorageObjectInUseProtection;TaintNodesByCondition;ValidatingAdmissionWebhook
	AdmissionControllers AdmissionControllers `json:"admissionControllers,omitempty"`
}

type AdditionalPort struct {
	// The name of this port within the Service created by Kamaji.
	// This must be a DNS_LABEL, must have unique names, and cannot be `kube-apiserver`, or `konnectivity-server`.
	Name string `json:"name"`
	// The IP protocol for this port. Supports "TCP", "UDP", and "SCTP".
	//+kubebuilder:validation:Enum=TCP;UDP;SCTP
	//+kubebuilder:default=TCP
	Protocol corev1.Protocol `json:"protocol,omitempty"`
	// The application protocol for this port.
	// This is used as a hint for implementations to offer richer behavior for protocols that they understand.
	// This field follows standard Kubernetes label syntax.
	// Valid values are either:
	//
	// * Un-prefixed protocol names - reserved for IANA standard service names (as per
	// RFC-6335 and https://www.iana.org/assignments/service-names).
	AppProtocol *string `json:"appProtocol,omitempty"`
	// The port that will be exposed by this service.
	Port int32 `json:"port"`
	// Number or name of the port to access on the pods of the Tenant Control Plane.
	// Number must be in the range 1 to 65535. Name must be an IANA_SVC_NAME.
	// If this is a string, it will be looked up as a named port in the
	// target Pod's container ports. If this is not specified, the value
	// of the 'port' field is used (an identity map).
	TargetPort intstr.IntOrString `json:"targetPort"`
}

// AdditionalMetadata defines which additional metadata, such as labels and annotations, must be attached to the created resource.
type AdditionalMetadata struct {
	Labels      map[string]string `json:"labels,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

// ControlPlane defines how the Tenant Control Plane Kubernetes resources must be created in the Admin Cluster,
// such as the number of Pod replicas, the Service resource, or the Ingress.
// +kubebuilder:validation:XValidation:rule="!(has(self.ingress) && has(self.gateway))",message="using both ingress and gateway is not supported"
type ControlPlane struct {
	// Defining the options for the deployed Tenant Control Plane as Deployment resource.
	Deployment DeploymentSpec `json:"deployment,omitempty"`
	// Defining the options for the Tenant Control Plane Service resource.
	Service ServiceSpec `json:"service"`
	// Defining the options for an Optional Ingress which will expose API Server of the Tenant Control Plane
	Ingress *IngressSpec `json:"ingress,omitempty"`
	// Defining the options for an Optional Gateway which will expose API Server of the Tenant Control Plane
	Gateway *GatewaySpec `json:"gateway,omitempty"`
}

// IngressSpec defines the options for the ingress which will expose API Server of the Tenant Control Plane.
type IngressSpec struct {
	AdditionalMetadata AdditionalMetadata `json:"additionalMetadata,omitempty"`
	IngressClassName   string             `json:"ingressClassName,omitempty"`
	// Hostname is an optional field which will be used as Ingress's Host. If it is not defined,
	// Ingress's host will be "<tenant>.<namespace>.<domain>", where domain is specified under NetworkProfileSpec
	Hostname string `json:"hostname,omitempty"`
}

// GatewaySpec defines the options for the Gateway which will expose API Server of the Tenant Control Plane.
type GatewaySpec struct {
	// AdditionalMetadata to add Labels and Annotations support.
	AdditionalMetadata AdditionalMetadata `json:"additionalMetadata,omitempty"`
	// GatewayParentRefs is the class of the Gateway resource to use.
	GatewayParentRefs []gatewayv1.ParentReference `json:"parentRefs,omitempty"`
	// Hostname is an optional field which will be used as a route hostname.
	Hostname gatewayv1.Hostname `json:"hostname,omitempty"`
}

type ControlPlaneComponentsResources struct {
	APIServer         *corev1.ResourceRequirements `json:"apiServer,omitempty"`
	ControllerManager *corev1.ResourceRequirements `json:"controllerManager,omitempty"`
	Scheduler         *corev1.ResourceRequirements `json:"scheduler,omitempty"`
	// Define the kine container resources.
	// Available only if Kamaji is running using Kine as backing storage.
	Kine *corev1.ResourceRequirements `json:"kine,omitempty"`
}

// ProbeSpec defines configurable parameters for a Kubernetes probe.
type ProbeSpec struct {
	// InitialDelaySeconds is the number of seconds after the container has started before the probe is initiated.
	//+kubebuilder:validation:Minimum=0
	InitialDelaySeconds *int32 `json:"initialDelaySeconds,omitempty"`
	// TimeoutSeconds is the number of seconds after which the probe times out.
	//+kubebuilder:validation:Minimum=1
	TimeoutSeconds *int32 `json:"timeoutSeconds,omitempty"`
	// PeriodSeconds is how often (in seconds) to perform the probe.
	//+kubebuilder:validation:Minimum=1
	PeriodSeconds *int32 `json:"periodSeconds,omitempty"`
	// SuccessThreshold is the minimum consecutive successes for the probe to be considered successful.
	// Must be 1 for liveness and startup probes.
	//+kubebuilder:validation:Minimum=1
	SuccessThreshold *int32 `json:"successThreshold,omitempty"`
	// FailureThreshold is the consecutive failure count required to consider the probe failed.
	//+kubebuilder:validation:Minimum=1
	FailureThreshold *int32 `json:"failureThreshold,omitempty"`
}

// ProbeSet defines per-probe-type configuration.
type ProbeSet struct {
	// Liveness defines parameters for the liveness probe.
	Liveness *ProbeSpec `json:"liveness,omitempty"`
	// Readiness defines parameters for the readiness probe.
	Readiness *ProbeSpec `json:"readiness,omitempty"`
	// Startup defines parameters for the startup probe.
	Startup *ProbeSpec `json:"startup,omitempty"`
}

// ControlPlaneProbes defines probe configuration for Control Plane components.
// Global probe settings (Liveness, Readiness, Startup) apply to all components.
// Per-component settings (APIServer, ControllerManager, Scheduler) override global settings.
type ControlPlaneProbes struct {
	// Liveness defines default parameters for liveness probes of all Control Plane components.
	Liveness *ProbeSpec `json:"liveness,omitempty"`
	// Readiness defines default parameters for readiness probes of all Control Plane components.
	Readiness *ProbeSpec `json:"readiness,omitempty"`
	// Startup defines default parameters for startup probes of all Control Plane components.
	Startup *ProbeSpec `json:"startup,omitempty"`
	// APIServer defines probe overrides for kube-apiserver, taking precedence over global probe settings.
	APIServer *ProbeSet `json:"apiServer,omitempty"`
	// ControllerManager defines probe overrides for kube-controller-manager, taking precedence over global probe settings.
	ControllerManager *ProbeSet `json:"controllerManager,omitempty"`
	// Scheduler defines probe overrides for kube-scheduler, taking precedence over global probe settings.
	Scheduler *ProbeSet `json:"scheduler,omitempty"`
}

// ControlPlaneContainerSecurityContexts defines security contexts for individual Control Plane component containers.
type ControlPlaneContainerSecurityContexts struct {
	// APIServer defines the security context for the kube-apiserver container.
	APIServer *corev1.SecurityContext `json:"apiServer,omitempty"`
	// ControllerManager defines the security context for the kube-controller-manager container.
	ControllerManager *corev1.SecurityContext `json:"controllerManager,omitempty"`
	// Scheduler defines the security context for the kube-scheduler container.
	Scheduler *corev1.SecurityContext `json:"scheduler,omitempty"`
}

type DeploymentSpec struct {
	// RegistrySettings allows to override the default images for the given Tenant Control Plane instance.
	// It could be used to point to a different container registry rather than the public one.
	//+kubebuilder:default={registry:"registry.k8s.io",apiServerImage:"kube-apiserver",controllerManagerImage:"kube-controller-manager",schedulerImage:"kube-scheduler"}
	RegistrySettings RegistrySettings `json:"registrySettings,omitempty"`
	//+kubebuilder:default=2
	Replicas *int32 `json:"replicas,omitempty"`
	// NodeSelector is a selector which must be true for the pod to fit on a node.
	// Selector which must match a node's labels for the pod to be scheduled on that node.
	// More info: https://kubernetes.io/docs/concepts/configuration/assign-pod-node/
	NodeSelector map[string]string `json:"nodeSelector,omitempty"`
	// RuntimeClassName refers to a RuntimeClass object in the node.k8s.io group, which should be used
	// to run the Tenant Control Plane pod. If no RuntimeClass resource matches the named class, the pod will not be run.
	// If unset or empty, the "legacy" RuntimeClass will be used, which is an implicit class with an
	// empty definition that uses the default runtime handler.
	// More info: https://git.k8s.io/enhancements/keps/sig-node/585-runtime-class
	RuntimeClassName string `json:"runtimeClassName,omitempty"`
	// Strategy describes how to replace existing pods with new ones for the given Tenant Control Plane.
	// Default value is set to Rolling Update, with a blue/green strategy.
	//+kubebuilder:default={type:"RollingUpdate",rollingUpdate:{maxUnavailable:0,maxSurge:"100%"}}
	Strategy appsv1.DeploymentStrategy `json:"strategy,omitempty"`
	// If specified, the Tenant Control Plane pod's tolerations.
	// More info: https://kubernetes.io/docs/concepts/scheduling-eviction/taint-and-toleration/
	Tolerations []corev1.Toleration `json:"tolerations,omitempty"`
	// If specified, the Tenant Control Plane pod's scheduling constraints.
	// More info: https://kubernetes.io/docs/tasks/configure-pod-container/assign-pods-nodes-using-node-affinity/
	Affinity *corev1.Affinity `json:"affinity,omitempty"`
	// TopologySpreadConstraints describes how the Tenant Control Plane pods ought to spread across topology
	// domains. Scheduler will schedule pods in a way which abides by the constraints.
	// In case of nil underlying LabelSelector, the Kamaji one for the given Tenant Control Plane will be used.
	// All topologySpreadConstraints are ANDed.
	TopologySpreadConstraints []corev1.TopologySpreadConstraint `json:"topologySpreadConstraints,omitempty"`
	// Resources defines the amount of memory and CPU to allocate to each component of the Control Plane
	// (kube-apiserver, controller-manager, and scheduler).
	Resources *ControlPlaneComponentsResources `json:"resources,omitempty"`
	// ExtraArgs allows adding additional arguments to the Control Plane components,
	// such as kube-apiserver, controller-manager, and scheduler. WARNING - This option
	// can override existing parameters and cause components to misbehave in unxpected ways.
	// Only modify if you know what you are doing.
	ExtraArgs             *ControlPlaneExtraArgs `json:"extraArgs,omitempty"`
	AdditionalMetadata    AdditionalMetadata     `json:"additionalMetadata,omitempty"`
	PodAdditionalMetadata AdditionalMetadata     `json:"podAdditionalMetadata,omitempty"`
	// AdditionalInitContainers allows adding additional init containers to the Control Plane deployment.
	AdditionalInitContainers []corev1.Container `json:"additionalInitContainers,omitempty"`
	// AdditionalContainers allows adding additional containers to the Control Plane deployment.
	AdditionalContainers []corev1.Container `json:"additionalContainers,omitempty"`
	// AdditionalVolumes allows to add additional volumes to the Control Plane deployment.
	AdditionalVolumes []corev1.Volume `json:"additionalVolumes,omitempty"`
	// AdditionalVolumeMounts allows to mount an additional volume into each component of the Control Plane
	// (kube-apiserver, controller-manager, and scheduler).
	AdditionalVolumeMounts *AdditionalVolumeMounts `json:"additionalVolumeMounts,omitempty"`
	// Probes defines the probe configuration for the Control Plane components
	// (kube-apiserver, controller-manager, and scheduler).
	// Override TimeoutSeconds, PeriodSeconds, and FailureThreshold for resource-constrained environments.
	Probes *ControlPlaneProbes `json:"probes,omitempty"`
	//+kubebuilder:default="default"
	// ServiceAccountName allows to specify the service account to be mounted to the pods of the Control plane deployment
	ServiceAccountName string `json:"serviceAccountName,omitempty"`
	// AutomountServiceAccountToken allows to enable the automatic mounting of the service account token to the pods of the Control plane deployment
	AutomountServiceAccountToken *bool `json:"automountServiceAccountToken,omitempty"`
	// ContainerSecurityContexts allows to specify the security context for the individual control plane components.
	ContainerSecurityContexts *ControlPlaneContainerSecurityContexts `json:"containerSecurityContexts,omitempty"`
	// PodSecurityContext allows to specify the security context for the control plane pod.
	PodSecurityContext *corev1.PodSecurityContext `json:"podSecurityContext,omitempty"`
}

// AdditionalVolumeMounts allows mounting additional volumes to the Control Plane components.
type AdditionalVolumeMounts struct {
	APIServer         []corev1.VolumeMount `json:"apiServer,omitempty"`
	ControllerManager []corev1.VolumeMount `json:"controllerManager,omitempty"`
	Scheduler         []corev1.VolumeMount `json:"scheduler,omitempty"`
}

// ControlPlaneExtraArgs allows specifying additional arguments to the Control Plane components.
// Extra arguments are applied last and override the defaults Kamaji sets.
type ControlPlaneExtraArgs struct {
	APIServer []string `json:"apiServer,omitempty"`
	// ControllerManager extra args. Kamaji sets --bind-address to the IPv6 wildcard "::"
	// (which also serves IPv4 on a dual-stack pod); on hosts with IPv6 disabled in the
	// kernel, override it to "0.0.0.0" here.
	ControllerManager []string `json:"controllerManager,omitempty"`
	// Scheduler extra args. Kamaji sets --bind-address to the IPv6 wildcard "::"
	// (which also serves IPv4 on a dual-stack pod); on hosts with IPv6 disabled in the
	// kernel, override it to "0.0.0.0" here.
	Scheduler []string `json:"scheduler,omitempty"`
	// Available only if Kamaji is running using Kine as backing storage.
	Kine []string `json:"kine,omitempty"`
}

type ServiceSpec struct {
	AdditionalMetadata AdditionalMetadata `json:"additionalMetadata,omitempty"`
	// AdditionalPorts allows adding additional ports to the Service generated Kamaji
	// which targets the Tenant Control Plane pods.
	AdditionalPorts []AdditionalPort `json:"additionalPorts,omitempty"`
	// ServiceType allows specifying how to expose the Tenant Control Plane.
	ServiceType ServiceType `json:"serviceType"`
	// AllocateLoadBalancerNodePorts defines whether NodePorts are automatically allocated
	// for the Service when serviceType is LoadBalancer. It maps directly to the Service's
	// spec.allocateLoadBalancerNodePorts. When nil, the Kubernetes default (true) applies,
	// preserving existing behaviour. Set to false to expose the Tenant Control Plane only
	// via the LoadBalancer IP and ClusterIP, without a per-node NodePort. This field is only
	// valid when serviceType is LoadBalancer; setting it with any other serviceType is
	// rejected by validation.
	//+optional
	AllocateLoadBalancerNodePorts *bool `json:"allocateLoadBalancerNodePorts,omitempty"`
	// Headless deploys the Tenant Control Plane Service as a headless Service
	// (spec.clusterIP: None): no Service VIP is allocated, and DNS resolves
	// directly to the backing pod IPs. It is only valid when serviceType is
	// ClusterIP, and requires networkProfile.address to be set, since a headless
	// Service has no VIP to announce as the control plane endpoint.
	//+optional
	//+kubebuilder:validation:XValidation:rule="self == oldSelf",message="Headless is immutable"
	Headless *bool `json:"headless,omitempty"`
	// IPFamilyPolicy maps directly to the generated Service's spec.ipFamilyPolicy.
	// When nil, the management cluster default applies, preserving existing behaviour.
	// PreferDualStack and RequireDualStack describe a dual-stack Service and expect
	// two entries in ipFamilies; a RequireDualStack policy that cannot be satisfied
	// (for example with a single family) is rejected by the API server and surfaces
	// as a reconcile error.
	//+optional
	//+kubebuilder:validation:Enum=SingleStack;PreferDualStack;RequireDualStack
	IPFamilyPolicy *corev1.IPFamilyPolicy `json:"ipFamilyPolicy,omitempty"`
	// IPFamilies maps directly to the generated Service's spec.ipFamilies. Order is
	// significant: the first entry is the primary family. When empty, the management
	// cluster default applies. A Service's IP families cannot be reduced or swapped
	// after creation (only a single-stack Service may be upgraded to dual-stack);
	// forbidden transitions are rejected by the API server and surface as a reconcile error.
	//+optional
	//+kubebuilder:validation:MaxItems=2
	//+kubebuilder:validation:items:Enum=IPv4;IPv6
	IPFamilies []corev1.IPFamily `json:"ipFamilies,omitempty"`
}

// AddonSpec defines the spec for every addon.
type AddonSpec struct {
	ImageOverrideTrait `json:",inline"`
}

type ImageOverrideTrait struct {
	// ImageRepository sets the container registry to pull images from.
	// if not set, the default ImageRepository will be used instead.
	ImageRepository string `json:"imageRepository,omitempty"`
	// ImageTag allows to specify a tag for the image.
	// In case this value is set, kubeadm does not change automatically the version of the above components during upgrades.
	ImageTag string `json:"imageTag,omitempty"`
}

// ExtraArgs allows adding additional arguments to said component.
// WARNING - This option can override existing konnectivity
// parameters and cause konnectivity components to misbehave in
// unxpected ways. Only modify if you know what you are doing.
type ExtraArgs []string

type KonnectivityServerSpec struct {
	// The port which Konnectivity server is listening to.
	Port int32 `json:"port"`
	// Container image version of the Konnectivity server.
	// If left empty, Kamaji will automatically inflect the version from the deployed Tenant Control Plane.
	//
	// WARNING: for last cut-off releases, the container image could be not available.
	Version string `json:"version,omitempty"`
	// Container image used by the Konnectivity server.
	//+kubebuilder:default=registry.k8s.io/kas-network-proxy/proxy-server
	Image string `json:"image,omitempty"`
	// Resources define the amount of CPU and memory to allocate to the Konnectivity server.
	Resources *corev1.ResourceRequirements `json:"resources,omitempty"`
	ExtraArgs ExtraArgs                    `json:"extraArgs,omitempty"`
	// SecurityContext defines the SecurityContext for the Konnectivity server container.
	SecurityContext *corev1.SecurityContext `json:"securityContext,omitempty"`
}

type KonnectivityAgentMode string

var (
	KonnectivityAgentModeDaemonSet  KonnectivityAgentMode = "DaemonSet"
	KonnectivityAgentModeDeployment KonnectivityAgentMode = "Deployment"
)

//+kubebuilder:validation:XValidation:rule="!(self.mode == 'DaemonSet' && has(self.replicas) && self.replicas != 0) && !(self.mode == 'Deployment' && has(self.replicas) && self.replicas == 0)",message="replicas must be 0 (or unset) when mode is DaemonSet, and greater than 0 (or unset) when mode is Deployment"

type KonnectivityAgentSpec struct {
	// AgentImage defines the container image for Konnectivity's agent.
	//+kubebuilder:default=registry.k8s.io/kas-network-proxy/proxy-agent
	Image string `json:"image,omitempty"`
	// Version for Konnectivity agent.
	// If left empty, Kamaji will automatically inflect the version from the deployed Tenant Control Plane.
	//
	// WARNING: for last cut-off releases, the container image could be not available.
	Version string `json:"version,omitempty"`
	// Tolerations for the deployed agent.
	// Can be customized to start the konnectivity-agent even if the nodes are not ready or tainted.
	//+kubebuilder:default={{key: "CriticalAddonsOnly", operator: "Exists"}}
	Tolerations []corev1.Toleration `json:"tolerations,omitempty"`
	ExtraArgs   ExtraArgs           `json:"extraArgs,omitempty"`
	// HostNetwork enables the konnectivity agent to use the Host network namespace.
	// By enabling this mode, the Agent doesn't need to wait for the CNI initialisation,
	// enabling a sort of out-of-band access to nodes for troubleshooting scenarios,
	// or when the agent needs direct access to the host network.
	//+kubebuilder:default=false
	HostNetwork bool `json:"hostNetwork,omitempty"`
	// Mode allows specifying the Agent deployment mode: Deployment, or DaemonSet (default).
	//+kubebuilder:default="DaemonSet"
	//+kubebuilder:validation:Enum=DaemonSet;Deployment
	Mode KonnectivityAgentMode `json:"mode,omitempty"`
	// Replicas defines the number of replicas when Mode is Deployment.
	// Must be 0 if Mode is DaemonSet.
	//+kubebuilder:validation:Optional
	Replicas *int32 `json:"replicas,omitempty"`
	// Resources define the amount of CPU and memory to allocate to the Konnectivity agent.
	//
	// When unset the agent container declares no requests or limits, which places
	// its Pod in the BestEffort QoS class. Since the agent tolerates all taints and
	// commonly runs alongside the cluster's heaviest workloads, BestEffort makes it
	// the first candidate for CPU starvation and eviction on a busy node, degrading
	// the very tunnel that `kubectl exec`, `kubectl logs` and `kubectl port-forward`
	// depend on. Setting requests here promotes the agent to Burstable so it is
	// scheduled with a guaranteed share of CPU.
	Resources *corev1.ResourceRequirements `json:"resources,omitempty"`
}

// KonnectivitySpec defines the spec for Konnectivity.
type KonnectivitySpec struct {
	//+kubebuilder:default={image:"registry.k8s.io/kas-network-proxy/proxy-server",port:8132}
	KonnectivityServerSpec KonnectivityServerSpec `json:"server,omitempty"`
	//+kubebuilder:default={image:"registry.k8s.io/kas-network-proxy/proxy-agent",mode:"DaemonSet"}
	KonnectivityAgentSpec KonnectivityAgentSpec `json:"agent,omitempty"`
}

// AddonsSpec defines the enabled addons and their features.
type AddonsSpec struct {
	// Enables the DNS addon in the Tenant Cluster.
	// The registry and the tag are configurable, the image is hard-coded to `coredns`.
	CoreDNS *AddonSpec `json:"coreDNS,omitempty"`
	// Enables the Konnectivity addon in the Tenant Cluster, required if the worker nodes are in a different network.
	Konnectivity *KonnectivitySpec `json:"konnectivity,omitempty"`
	// Enables the kube-proxy addon in the Tenant Cluster.
	// The registry and the tag are configurable, the image is hard-coded to `kube-proxy`.
	KubeProxy *AddonSpec `json:"kubeProxy,omitempty"`
}

type Permissions struct {
	BlockCreate bool `json:"blockCreation,omitempty"`
	BlockUpdate bool `json:"blockUpdate,omitempty"`
	BlockDelete bool `json:"blockDeletion,omitempty"`
}

func (p *Permissions) HasAnyLimitation() bool {
	if p.BlockCreate || p.BlockUpdate || p.BlockDelete {
		return true
	}

	return false
}

// DataStoreOverride defines which kubernetes resource will be stored in a dedicated datastore.
type DataStoreOverride struct {
	// Resource specifies which kubernetes resource to target.
	Resource string `json:"resource,omitempty"`
	// DataStore specifies the DataStore that should be used to store the Kubernetes data for the given Resource.
	DataStore string `json:"dataStore,omitempty"`
}

// SecuritySpec groups the security settings of the Tenant Control Plane.
type SecuritySpec struct {
	// PKI configures the Tenant Control Plane certificates and keys.
	//+kubebuilder:default={}
	PKI PKISpec `json:"pki,omitempty"`
}

// PKICertificate references a Secret that provides a certificate or key for the Tenant Control Plane.
// Presence of an entry means Kamaji must use that Secret; omission means Kamaji generates the material.
// +kubebuilder:validation:XValidation:rule="size(self.secretRef.name) > 0", message="secretRef.name is required"
type PKICertificate struct {
	// SecretRef points to a Secret in the TenantControlPlane namespace.
	// For CA, API Server, kubelet client and front-proxy entries the Secret must contain
	// tls.crt and tls.key (as produced by cert-manager kubernetes Secrets).
	// ca and frontProxyCA must include tls.key: Kamaji signs kubeconfigs, konnectivity and leaf
	// certificates with those private keys.
	// For serviceAccount the Secret may be of any type and must contain tls.key; the public key
	// is derived from the private key. kubernetes.io/tls is not required and is unsuitable when
	// only a key is provided, because that type requires tls.crt.
	SecretRef corev1.LocalObjectReference `json:"secretRef"`
}

// PKISpec configures the Tenant Control Plane certificates and keys.
// Each optional entry references a user-provided Secret; any entry left out is generated by Kamaji.
// +kubebuilder:validation:XValidation:rule="!has(self.apiServer) || has(self.ca)", message="apiServer requires ca"
// +kubebuilder:validation:XValidation:rule="!has(self.kubeletClient) || has(self.ca)", message="kubeletClient requires ca"
// +kubebuilder:validation:XValidation:rule="!has(self.frontProxyClient) || has(self.frontProxyCA)", message="frontProxyClient requires frontProxyCA"
type PKISpec struct {
	// CA references the Kubernetes CA certificate and private key (tls.crt and tls.key).
	// Immutable after creation: adding, removing or changing the reference is not supported.
	CA *PKICertificate `json:"ca,omitempty"`
	// APIServer references the kube-apiserver serving certificate and private key (tls.crt and tls.key).
	// The certificate must be signed by the CA referenced in ca.
	APIServer *PKICertificate `json:"apiServer,omitempty"`
	// KubeletClient references the API Server to kubelet client certificate and private key (tls.crt and tls.key).
	// The certificate must be signed by the CA referenced in ca.
	KubeletClient *PKICertificate `json:"kubeletClient,omitempty"`
	// FrontProxyCA references the front-proxy CA certificate and private key (tls.crt and tls.key).
	// Immutable after creation: adding, removing or changing the reference is not supported.
	FrontProxyCA *PKICertificate `json:"frontProxyCA,omitempty"`
	// FrontProxyClient references the front-proxy client certificate and private key (tls.crt and tls.key).
	// The certificate must be signed by the CA referenced in frontProxyCA.
	FrontProxyClient *PKICertificate `json:"frontProxyClient,omitempty"`
	// ServiceAccount references the service-account signing private key (tls.key).
	// The public key is derived from the private key. Immutable after creation: adding, removing
	// or changing the reference is not supported.
	ServiceAccount *PKICertificate `json:"serviceAccount,omitempty"`
}

// HasProvidedCertificates reports whether any certificate or key is supplied by the user.
func (p *PKISpec) HasProvidedCertificates() bool {
	if p == nil {
		return false
	}

	return p.CA != nil ||
		p.APIServer != nil ||
		p.KubeletClient != nil ||
		p.FrontProxyCA != nil ||
		p.FrontProxyClient != nil ||
		p.ServiceAccount != nil
}

// SecretNames returns the names of Secrets referenced by provided PKI entries.
func (p *PKISpec) SecretNames() []string {
	if p == nil {
		return nil
	}

	refs := []*PKICertificate{p.CA, p.APIServer, p.KubeletClient, p.FrontProxyCA, p.FrontProxyClient, p.ServiceAccount}
	names := make([]string, 0, len(refs))
	seen := map[string]struct{}{}

	for _, ref := range refs {
		if ref == nil || ref.SecretRef.Name == "" {
			continue
		}
		if _, ok := seen[ref.SecretRef.Name]; ok {
			continue
		}
		seen[ref.SecretRef.Name] = struct{}{}
		names = append(names, ref.SecretRef.Name)
	}

	return names
}

// TenantControlPlaneSpec defines the desired state of TenantControlPlane.
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.dataStore) || has(self.dataStore)", message="unsetting the dataStore is not supported"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.dataStoreSchema) || has(self.dataStoreSchema)", message="unsetting the dataStoreSchema is not supported"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.dataStoreUsername) || has(self.dataStoreUsername)", message="unsetting the dataStoreUsername is not supported"
// +kubebuilder:validation:XValidation:rule="!has(self.networkProfile.loadBalancerSourceRanges) || (size(self.networkProfile.loadBalancerSourceRanges) == 0 || self.controlPlane.service.serviceType == 'LoadBalancer')", message="LoadBalancer source ranges are supported only with LoadBalancer service type"
// +kubebuilder:validation:XValidation:rule="!has(self.networkProfile.loadBalancerClass) || self.controlPlane.service.serviceType == 'LoadBalancer'", message="LoadBalancerClass is supported only with LoadBalancer service type"
// +kubebuilder:validation:XValidation:rule="!has(self.controlPlane.service.allocateLoadBalancerNodePorts) || self.controlPlane.service.serviceType == 'LoadBalancer'", message="allocateLoadBalancerNodePorts is supported only with LoadBalancer service type"
// +kubebuilder:validation:XValidation:rule="!has(self.controlPlane.service.headless) || !self.controlPlane.service.headless || self.controlPlane.service.serviceType == 'ClusterIP'", message="headless is supported only with ClusterIP service type"
// +kubebuilder:validation:XValidation:rule="!has(self.controlPlane.service.headless) || !self.controlPlane.service.headless || has(self.networkProfile.address) && self.networkProfile.address != ''", message="headless requires networkProfile.address to be set, since a headless Service has no VIP to announce"
// +kubebuilder:validation:XValidation:rule="has(self.controlPlane.service.headless) == has(oldSelf.controlPlane.service.headless)", message="headless cannot be set or unset at runtime"
// +kubebuilder:validation:XValidation:rule="self.controlPlane.service.serviceType != 'LoadBalancer' || (oldSelf.controlPlane.service.serviceType != 'LoadBalancer' && self.controlPlane.service.serviceType == 'LoadBalancer') || has(self.networkProfile.loadBalancerClass) == has(oldSelf.networkProfile.loadBalancerClass)",message="LoadBalancerClass cannot be set or unset at runtime"
// +kubebuilder:validation:XValidation:rule="!has(self.controlPlane.service.ipFamilyPolicy) || self.controlPlane.service.ipFamilyPolicy != 'SingleStack' || !has(self.controlPlane.service.ipFamilies) || size(self.controlPlane.service.ipFamilies) <= 1", message="ipFamilies must contain at most one entry when ipFamilyPolicy is SingleStack"
// +kubebuilder:validation:XValidation:rule="!has(self.controlPlane.service.ipFamilies) || size(self.controlPlane.service.ipFamilies) < 2 || self.controlPlane.service.ipFamilies[0] != self.controlPlane.service.ipFamilies[1]", message="ipFamilies entries must be unique"
// +kubebuilder:validation:XValidation:rule="!has(self.security.pki.apiServer) || !has(self.networkProfile.certSANs) || size(self.networkProfile.certSANs) == 0", message="networkProfile.certSANs cannot be set when security.pki.apiServer is provided"
// +kubebuilder:validation:XValidation:rule="has(self.security.pki.ca) == has(oldSelf.security.pki.ca)", message="security.pki.ca cannot be set or unset at runtime"
// +kubebuilder:validation:XValidation:rule="!has(self.security.pki.ca) || !has(oldSelf.security.pki.ca) || self.security.pki.ca == oldSelf.security.pki.ca", message="security.pki.ca is immutable"
// +kubebuilder:validation:XValidation:rule="has(self.security.pki.frontProxyCA) == has(oldSelf.security.pki.frontProxyCA)", message="security.pki.frontProxyCA cannot be set or unset at runtime"
// +kubebuilder:validation:XValidation:rule="!has(self.security.pki.frontProxyCA) || !has(oldSelf.security.pki.frontProxyCA) || self.security.pki.frontProxyCA == oldSelf.security.pki.frontProxyCA", message="security.pki.frontProxyCA is immutable"
// +kubebuilder:validation:XValidation:rule="has(self.security.pki.serviceAccount) == has(oldSelf.security.pki.serviceAccount)", message="security.pki.serviceAccount cannot be set or unset at runtime"
// +kubebuilder:validation:XValidation:rule="!has(self.security.pki.serviceAccount) || !has(oldSelf.security.pki.serviceAccount) || self.security.pki.serviceAccount == oldSelf.security.pki.serviceAccount", message="security.pki.serviceAccount is immutable"

type TenantControlPlaneSpec struct {
	// WritePermissions allows to select which operations (create, delete, update) must be blocked:
	// by default, all actions are allowed, and API Server can write to its Datastore.
	//
	// By blocking all actions, the Tenant Control Plane can enter in a Read Only mode:
	// this phase can be used to prevent Datastore quota exhaustion or for your own business logic
	// (e.g.: blocking creation and update, but allowing deletion to "clean up" space).
	WritePermissions Permissions `json:"writePermissions,omitempty"`
	// DataStore specifies the DataStore that should be used to store the Kubernetes data for the given Tenant Control Plane.
	// When Kamaji runs with the default DataStore flag, all empty values will inherit the default value.
	// By leaving it empty and running Kamaji with no default DataStore flag, it is possible to achieve automatic assignment to a specific DataStore object.
	//
	// Migration from one DataStore to another backed by the same Driver is possible. See: https://kamaji.clastix.io/guides/datastore-migration/
	// Migration from one DataStore to another backed by a different Driver is not supported.
	DataStore string `json:"dataStore,omitempty"`
	// DataStoreSchema allows to specify the name of the database (for relational DataStores) or the key prefix (for etcd). This
	// value is optional and immutable. Note that Kamaji currently doesn't ensure that DataStoreSchema values are unique. It's up
	// to the user to avoid clashes between different TenantControlPlanes. If not set upon creation, Kamaji will default the
	// DataStoreSchema by concatenating the namespace and name of the TenantControlPlane.
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="changing the dataStoreSchema is not supported"
	DataStoreSchema string `json:"dataStoreSchema,omitempty"`
	// DataStoreUsername allows to specify the username of the database (for relational DataStores). This
	// value is optional and immutable. Note that Kamaji currently doesn't ensure that DataStoreUsername values are unique. It's up
	// to the user to avoid clashes between different TenantControlPlanes. If not set upon creation, Kamaji will default the
	// DataStoreUsername by concatenating the namespace and name of the TenantControlPlane.
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="changing the dataStoreUsername is not supported"
	DataStoreUsername string `json:"dataStoreUsername,omitempty"`
	// DataStoreOverride defines which kubernetes resources will be stored in dedicated datastores.
	DataStoreOverrides []DataStoreOverride `json:"dataStoreOverrides,omitempty"`
	ControlPlane       ControlPlane        `json:"controlPlane"`
	// Kubernetes specification for tenant control plane
	Kubernetes KubernetesSpec `json:"kubernetes"`
	// NetworkProfile specifies how the network is
	//+kubebuilder:default={}
	NetworkProfile NetworkProfileSpec `json:"networkProfile,omitempty"`
	// Addons contain which addons are enabled
	Addons AddonsSpec `json:"addons,omitempty"`
	// Security contains the security settings of the Tenant Control Plane.
	//+kubebuilder:default={}
	Security SecuritySpec `json:"security,omitempty"`
}

//+kubebuilder:object:root=true
//+kubebuilder:subresource:status
//+kubebuilder:subresource:scale:specpath=.spec.controlPlane.deployment.replicas,statuspath=.status.kubernetesResources.deployment.replicas,selectorpath=.status.kubernetesResources.deployment.selector
//+kubebuilder:resource:categories=kamaji,shortName=tcp
//+kubebuilder:printcolumn:name="Version",type="string",JSONPath=".spec.kubernetes.version",description="Kubernetes version"
//+kubebuilder:printcolumn:name="Installed Version",type="string",JSONPath=".status.kubernetesResources.version.version",description="The actual installed Kubernetes version from status"
//+kubebuilder:printcolumn:name="Status",type="string",JSONPath=".status.kubernetesResources.version.status",description="Status"
//+kubebuilder:printcolumn:name="Control-Plane endpoint",type="string",JSONPath=".status.controlPlaneEndpoint",description="Tenant Control Plane Endpoint (API server)"
//+kubebuilder:printcolumn:name="Kubeconfig",type="string",JSONPath=".status.kubeconfig.admin.secretName",description="Secret which contains admin kubeconfig"
//+kubebuilder:printcolumn:name="Datastore",type="string",JSONPath=".status.storage.dataStoreName",description="DataStore actually used"
//+kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp",description="Age"
//+kubebuilder:metadata:annotations={"cert-manager.io/inject-ca-from=kamaji-system/kamaji-serving-cert"}

// TenantControlPlane is the Schema for the tenantcontrolplanes API.
type TenantControlPlane struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   TenantControlPlaneSpec   `json:"spec,omitempty"`
	Status TenantControlPlaneStatus `json:"status,omitempty"`
}

//+kubebuilder:object:root=true

// TenantControlPlaneList contains a list of TenantControlPlane.
type TenantControlPlaneList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []TenantControlPlane `json:"items"`
}
