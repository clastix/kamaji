// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package controlplane

import (
	"slices"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	pointer "k8s.io/utils/ptr"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
	"github.com/clastix/kamaji/internal/utilities"
)

func TestControlplaneDeployment(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Controlplane Deployment Suite")
}

var _ = Describe("Controlplane Deployment", func() {
	var d Deployment
	BeforeEach(func() {
		d = Deployment{
			DataStoreOverrides: []DataStoreOverrides{{
				Resource: "/events",
				DataStore: kamajiv1alpha1.DataStore{
					Spec: kamajiv1alpha1.DataStoreSpec{
						Endpoints: kamajiv1alpha1.Endpoints{"etcd-0", "etcd-1", "etcd-2"},
					},
				},
			}},
		}
	})

	Describe("DataStoreOverrides flag generation", func() {
		It("drops the flag after DataStoreOverrides are removed", func() {
			d.DataStore.Spec.Driver = kamajiv1alpha1.EtcdDriver
			tcp := kamajiv1alpha1.TenantControlPlane{}
			first := d.buildKubeAPIServerCommand(tcp, "192.0.2.1", nil)
			Expect(first).To(ContainElement("--etcd-servers-overrides=/events#https://etcd-0;https://etcd-1;https://etcd-2"))

			d.DataStoreOverrides = nil
			current := append(first, "--watch-cache=false")
			got := d.buildKubeAPIServerCommand(tcp, "192.0.2.1", current)
			Expect(got).To(ContainElement("--watch-cache=false"))
			Expect(got).To(Equal(d.buildKubeAPIServerCommand(tcp, "192.0.2.1", []string{"--watch-cache=false"})))
		})

		It("keeps user extraArgs after DataStoreOverrides are emptied", func() {
			d.DataStore.Spec.Driver = kamajiv1alpha1.EtcdDriver
			extraArgs := []string{
				"--service-account-issuer=https://issuer-two.example.com",
				"--service-account-issuer=https://issuer-one.example.com",
				"--etcd-servers-overrides=/events#https://custom-etcd",
			}
			tcp := kamajiv1alpha1.TenantControlPlane{}
			tcp.Spec.ControlPlane.Deployment.ExtraArgs = &kamajiv1alpha1.ControlPlaneExtraArgs{APIServer: extraArgs}
			first := d.buildKubeAPIServerCommand(tcp, "192.0.2.1", nil)

			d.DataStoreOverrides = []DataStoreOverrides{}
			got := d.buildKubeAPIServerCommand(tcp, "192.0.2.1", first)
			Expect(got).To(Equal(d.buildKubeAPIServerCommand(tcp, "192.0.2.1", nil)))
			Expect(got[len(got)-len(extraArgs):]).To(Equal(extraArgs))
		})

		It("should generate valid --etcd-servers-overrides value", func() {
			etcdSerVersOverrides := d.etcdServersOverrides()
			Expect(etcdSerVersOverrides).To(Equal("/events#https://etcd-0;https://etcd-1;https://etcd-2"))
		})
		It("should generate valid --etcd-servers-overrides value with 2 DataStoreOverrides", func() {
			d.DataStoreOverrides = append(d.DataStoreOverrides, DataStoreOverrides{
				Resource: "/pods",
				DataStore: kamajiv1alpha1.DataStore{
					Spec: kamajiv1alpha1.DataStoreSpec{
						Endpoints: kamajiv1alpha1.Endpoints{"etcd-3", "etcd-4", "etcd-5"},
					},
				},
			})
			etcdSerVersOverrides := d.etcdServersOverrides()
			Expect(etcdSerVersOverrides).To(Equal("/events#https://etcd-0;https://etcd-1;https://etcd-2,/pods#https://etcd-3;https://etcd-4;https://etcd-5"))
		})
	})

	Describe("applyProbeOverrides", func() {
		var probe *corev1.Probe

		BeforeEach(func() {
			probe = &corev1.Probe{
				InitialDelaySeconds: 0,
				TimeoutSeconds:      1,
				PeriodSeconds:       10,
				SuccessThreshold:    1,
				FailureThreshold:    3,
			}
		})

		It("should not modify probe when spec is nil", func() {
			applyProbeOverrides(probe, nil)
			Expect(probe.InitialDelaySeconds).To(Equal(int32(0)))
			Expect(probe.TimeoutSeconds).To(Equal(int32(1)))
			Expect(probe.PeriodSeconds).To(Equal(int32(10)))
			Expect(probe.SuccessThreshold).To(Equal(int32(1)))
			Expect(probe.FailureThreshold).To(Equal(int32(3)))
		})

		It("should override only FailureThreshold when only it is set", func() {
			spec := &kamajiv1alpha1.ProbeSpec{
				FailureThreshold: pointer.To(int32(30)),
			}
			applyProbeOverrides(probe, spec)
			Expect(probe.FailureThreshold).To(Equal(int32(30)))
			Expect(probe.InitialDelaySeconds).To(Equal(int32(0)))
			Expect(probe.TimeoutSeconds).To(Equal(int32(1)))
			Expect(probe.PeriodSeconds).To(Equal(int32(10)))
			Expect(probe.SuccessThreshold).To(Equal(int32(1)))
		})

		It("should override all fields when all are set", func() {
			spec := &kamajiv1alpha1.ProbeSpec{
				InitialDelaySeconds: pointer.To(int32(15)),
				TimeoutSeconds:      pointer.To(int32(5)),
				PeriodSeconds:       pointer.To(int32(30)),
				SuccessThreshold:    pointer.To(int32(2)),
				FailureThreshold:    pointer.To(int32(10)),
			}
			applyProbeOverrides(probe, spec)
			Expect(probe.InitialDelaySeconds).To(Equal(int32(15)))
			Expect(probe.TimeoutSeconds).To(Equal(int32(5)))
			Expect(probe.PeriodSeconds).To(Equal(int32(30)))
			Expect(probe.SuccessThreshold).To(Equal(int32(2)))
			Expect(probe.FailureThreshold).To(Equal(int32(10)))
		})

		It("should cascade global then component overrides", func() {
			global := &kamajiv1alpha1.ProbeSpec{
				FailureThreshold: pointer.To(int32(10)),
				PeriodSeconds:    pointer.To(int32(20)),
			}
			applyProbeOverrides(probe, global)

			component := &kamajiv1alpha1.ProbeSpec{
				FailureThreshold: pointer.To(int32(60)),
			}
			applyProbeOverrides(probe, component)

			Expect(probe.FailureThreshold).To(Equal(int32(60)))
			Expect(probe.PeriodSeconds).To(Equal(int32(20)))
			Expect(probe.TimeoutSeconds).To(Equal(int32(1)))
			Expect(probe.InitialDelaySeconds).To(Equal(int32(0)))
			Expect(probe.SuccessThreshold).To(Equal(int32(1)))
		})

		It("should not panic when probe is nil", func() {
			spec := &kamajiv1alpha1.ProbeSpec{PeriodSeconds: pointer.To(int32(20))}
			Expect(func() { applyProbeOverrides(nil, spec) }).ToNot(Panic())
		})
	})

	Describe("mergeAPIServerArgs", func() {
		var (
			safeDefaults map[string]string
			managed      map[string]string
		)

		BeforeEach(func() {
			safeDefaults = map[string]string{
				"--authorization-mode":     "Node,RBAC",
				"--service-account-issuer": "https://kubernetes.default.svc.cluster.local",
			}
			managed = map[string]string{
				"--secure-port":              "6443",
				"--service-cluster-ip-range": "10.96.0.0/12",
			}
		})

		It("applies safe defaults when the user did not provide them", func() {
			got := mergeAPIServerArgs(nil, nil, safeDefaults, managed)
			Expect(got).To(ContainElement("--authorization-mode=Node,RBAC"))
			Expect(got).To(ContainElement("--service-account-issuer=https://kubernetes.default.svc.cluster.local"))
		})

		It("lets the user override a safe default", func() {
			user := []string{"--authorization-mode=AlwaysAllow"}
			got := mergeAPIServerArgs(nil, user, safeDefaults, managed)
			Expect(got).To(ContainElement("--authorization-mode=AlwaysAllow"))
			Expect(got).NotTo(ContainElement("--authorization-mode=Node,RBAC"))
		})

		It("ignores user attempts to override a managed flag", func() {
			user := []string{"--secure-port=9443"}
			got := mergeAPIServerArgs(nil, user, safeDefaults, managed)
			Expect(got).To(ContainElement("--secure-port=6443"))
			Expect(got).NotTo(ContainElement("--secure-port=9443"))
		})

		It("preserves multiple user values for a repeatable flag", func() {
			user := []string{
				"--service-account-issuer=https://issuer-one.example.com",
				"--service-account-issuer=https://issuer-two.example.com",
			}
			got := mergeAPIServerArgs(nil, user, safeDefaults, managed)
			Expect(got).To(ContainElement("--service-account-issuer=https://issuer-one.example.com"))
			Expect(got).To(ContainElement("--service-account-issuer=https://issuer-two.example.com"))
			Expect(got).NotTo(ContainElement("--service-account-issuer=https://kubernetes.default.svc.cluster.local"))
		})

		It("sorts Kamaji-owned flags and appends user extras verbatim at the end", func() {
			user := []string{
				"--service-account-issuer=https://issuer-one.example.com",
				"--service-account-issuer=https://issuer-two.example.com",
				"--audit-log-path=/var/log/audit.log",
			}
			got := mergeAPIServerArgs(nil, user, safeDefaults, managed)
			Expect(got).To(Equal([]string{
				"--authorization-mode=Node,RBAC",
				"--secure-port=6443",
				"--service-cluster-ip-range=10.96.0.0/12",
				"--service-account-issuer=https://issuer-one.example.com",
				"--service-account-issuer=https://issuer-two.example.com",
				"--audit-log-path=/var/log/audit.log",
			}))
		})

		It("preserves foreign flags from current, sorted within the Kamaji-owned segment", func() {
			current := []string{"--egress-selector-config-file=/etc/kubernetes/konnectivity/egress.yaml"}
			got := mergeAPIServerArgs(current, nil, safeDefaults, managed)
			Expect(got).To(Equal([]string{
				"--authorization-mode=Node,RBAC",
				"--egress-selector-config-file=/etc/kubernetes/konnectivity/egress.yaml",
				"--secure-port=6443",
				"--service-account-issuer=https://kubernetes.default.svc.cluster.local",
				"--service-cluster-ip-range=10.96.0.0/12",
			}))
		})
	})

	Describe("resetKubeAPIServerFlags", func() {
		var (
			deployment *appsv1.Deployment
			tcp        kamajiv1alpha1.TenantControlPlane
		)

		BeforeEach(func() {
			deployment = &appsv1.Deployment{}
			deployment.Spec.Template.Spec.Containers = []corev1.Container{{
				Name: apiServerContainerName,
				Args: []string{"--audit-log-path=/var/log/audit.log", "--secure-port=6443"},
			}}
			tcp = kamajiv1alpha1.TenantControlPlane{}
		})

		It("keeps the args when extra args were never set", func() {
			d.resetKubeAPIServerFlags(deployment, tcp)

			Expect(deployment.Spec.Template.Spec.Containers[0].Args).To(HaveLen(2))
			Expect(deployment.GetAnnotations()).To(BeEmpty())
		})

		It("resets the args when the extraArgs block is removed", func() {
			previous, err := utilities.CalculateStringSliceChecksum([]string{"--audit-log-path=/var/log/audit.log"})
			Expect(err).ToNot(HaveOccurred())
			deployment.SetAnnotations(map[string]string{apiServerFlagsAnnotation: previous})

			d.resetKubeAPIServerFlags(deployment, tcp)

			Expect(deployment.Spec.Template.Spec.Containers[0].Args).To(BeEmpty())
		})
	})

	Describe("etcd compaction interval flag", func() {
		var tcp kamajiv1alpha1.TenantControlPlane

		BeforeEach(func() {
			tcp = kamajiv1alpha1.TenantControlPlane{}
			d.DataStore.Spec.Driver = kamajiv1alpha1.EtcdDriver
		})

		It("forces 0 on a shared DataStore, ignoring user extraArgs", func() {
			tcp.Spec.ControlPlane.Deployment.ExtraArgs = &kamajiv1alpha1.ControlPlaneExtraArgs{
				APIServer: []string{"--etcd-compaction-interval=1m"},
			}

			got := d.buildKubeAPIServerCommand(tcp, "192.0.2.1", nil)

			Expect(got).To(ContainElement("--etcd-compaction-interval=0"))
			Expect(got).NotTo(ContainElement("--etcd-compaction-interval=1m"))
		})

		It("defaults to 5m on an exclusive DataStore", func() {
			d.DataStore.Spec.Exclusive = true

			got := d.buildKubeAPIServerCommand(tcp, "192.0.2.1", nil)

			Expect(got).To(ContainElement("--etcd-compaction-interval=5m"))
		})

		It("lets the user set the interval on an exclusive DataStore", func() {
			d.DataStore.Spec.Exclusive = true
			tcp.Spec.ControlPlane.Deployment.ExtraArgs = &kamajiv1alpha1.ControlPlaneExtraArgs{
				APIServer: []string{"--etcd-compaction-interval=1m"},
			}

			got := d.buildKubeAPIServerCommand(tcp, "192.0.2.1", nil)

			Expect(got).To(ContainElement("--etcd-compaction-interval=1m"))
			Expect(got).NotTo(ContainElement(HavePrefix("--etcd-compaction-interval=0")))
			Expect(got).NotTo(ContainElement("--etcd-compaction-interval=5m"))
		})

		It("replaces the stale 0 after migrating to an exclusive DataStore", func() {
			shared := d.buildKubeAPIServerCommand(tcp, "192.0.2.1", nil)

			d.DataStore.Spec.Exclusive = true
			got := d.buildKubeAPIServerCommand(tcp, "192.0.2.1", shared)

			Expect(got).To(ContainElement("--etcd-compaction-interval=5m"))
			Expect(got).NotTo(ContainElement("--etcd-compaction-interval=0"))
		})
	})

	Describe("Konnectivity egress selector flag", func() {
		var tcp kamajiv1alpha1.TenantControlPlane

		JustBeforeEach(func() {
			tcp = kamajiv1alpha1.TenantControlPlane{}
			tcp.Spec.Addons.Konnectivity = &kamajiv1alpha1.KonnectivitySpec{}
			tcp.Spec.NetworkProfile.Port = 7443
		})

		It("renders the flag in sorted position when the addon is enabled", func() {
			got := d.buildKubeAPIServerCommand(tcp, "1.2.3.4", nil)

			Expect(got).To(ContainElement(egressSelectorConfigurationFlag + "=" + konnectivityEgressSelectorConfigurationPath))
			Expect(slices.IsSorted(got)).To(BeTrue())
			// In the sorted segment, the egress selector flag lands between
			// --client-ca-file and --enable-admission-plugins.
			Expect(utilities.ArgsFromSliceToMap(got)).To(HaveKey(egressSelectorConfigurationFlag))
		})

		It("omits the flag when the addon is disabled", func() {
			tcp.Spec.Addons.Konnectivity = nil

			got := d.buildKubeAPIServerCommand(tcp, "1.2.3.4", nil)

			Expect(got).NotTo(ContainElement(ContainSubstring(egressSelectorConfigurationFlag + "=")))
		})

		It("is deterministic across reconciler passes, regardless of the current args ordering", func() {
			first := d.buildKubeAPIServerCommand(tcp, "1.2.3.4", nil)
			// Simulate the previous buggy flow: the addon appended the flag at
			// the end of the rendered args on a second pass.
			dst := slices.Clone(first)
			dst = append(dst, egressSelectorConfigurationFlag+"="+konnectivityEgressSelectorConfigurationPath)
			// The next reconcile must not reorder the flags: same spec, same args.
			second := d.buildKubeAPIServerCommand(tcp, "1.2.3.4", dst)

			Expect(second).To(Equal(first))
		})
	})

	Describe("Konnectivity removal", func() {
		It("restores the pod spec the addon was built onto", func() {
			deployment := &appsv1.Deployment{}
			deployment.Spec.Template.Spec = corev1.PodSpec{
				Containers: []corev1.Container{{Name: apiServerContainerName}},
				Volumes:    []corev1.Volume{{Name: kubernetesPKIVolumeName}},
			}
			podSpec := &deployment.Spec.Template.Spec
			original := podSpec.DeepCopy()

			tcp := kamajiv1alpha1.TenantControlPlane{}
			tcp.Spec.ControlPlane.Deployment.Replicas = pointer.To(int32(2))
			tcp.Spec.Addons.Konnectivity = &kamajiv1alpha1.KonnectivitySpec{}
			tcp.Status.Addons.Konnectivity.ConfigMap.Name = "egress-selector"
			tcp.Status.Addons.Konnectivity.Kubeconfig.SecretName = "konnectivity-kubeconfig"

			k := Konnectivity{}
			k.Build(deployment, tcp)
			Expect(podSpec.Volumes).To(ContainElement(HaveField("Name", konnectivityServerKubeconfigVolume)))

			k.RemovingContainer(podSpec)
			k.RemovingKubeAPIServerContainerArg(podSpec)
			k.RemovingVolumes(podSpec)
			k.RemovingVolumeMounts(podSpec)

			Expect(podSpec).To(Equal(original))
		})
	})

	Describe("control plane probes", func() {
		// helper: find a container by name in a built PodSpec
		containerByName := func(spec *corev1.PodSpec, name string) corev1.Container {
			for _, c := range spec.Containers {
				if c.Name == name {
					return c
				}
			}
			Fail("container not found: " + name)

			return corev1.Container{}
		}

		It("renders a readiness probe for kube-scheduler on /healthz:10259", func() {
			podSpec := &corev1.PodSpec{}
			d.buildScheduler(podSpec, kamajiv1alpha1.TenantControlPlane{})

			c := containerByName(podSpec, "kube-scheduler")
			Expect(c.ReadinessProbe).ToNot(BeNil())
			Expect(c.ReadinessProbe.HTTPGet.Path).To(Equal("/healthz"))
			Expect(c.ReadinessProbe.HTTPGet.Port.IntValue()).To(Equal(10259))
			Expect(c.ReadinessProbe.HTTPGet.Scheme).To(Equal(corev1.URISchemeHTTPS))
			Expect(c.ReadinessProbe.PeriodSeconds).To(Equal(int32(10)))
		})

		It("renders a readiness probe for kube-controller-manager on /healthz:10257", func() {
			podSpec := &corev1.PodSpec{}
			d.buildControllerManager(podSpec, kamajiv1alpha1.TenantControlPlane{})

			c := containerByName(podSpec, "kube-controller-manager")
			Expect(c.ReadinessProbe).ToNot(BeNil())
			Expect(c.ReadinessProbe.HTTPGet.Path).To(Equal("/healthz"))
			Expect(c.ReadinessProbe.HTTPGet.Port.IntValue()).To(Equal(10257))
			Expect(c.ReadinessProbe.HTTPGet.Scheme).To(Equal(corev1.URISchemeHTTPS))
		})

		It("cascades global then component readiness overrides onto the scheduler", func() {
			tcp := kamajiv1alpha1.TenantControlPlane{}
			tcp.Spec.ControlPlane.Deployment.Probes = &kamajiv1alpha1.ControlPlaneProbes{
				Readiness: &kamajiv1alpha1.ProbeSpec{PeriodSeconds: pointer.To(int32(20))},
				Scheduler: &kamajiv1alpha1.ProbeSet{
					Readiness: &kamajiv1alpha1.ProbeSpec{PeriodSeconds: pointer.To(int32(30))},
				},
			}

			podSpec := &corev1.PodSpec{}
			d.buildScheduler(podSpec, tcp)

			c := containerByName(podSpec, "kube-scheduler")
			Expect(c.ReadinessProbe.PeriodSeconds).To(Equal(int32(30))) // component wins over global
		})

		It("applies a global-only readiness override to the scheduler", func() {
			tcp := kamajiv1alpha1.TenantControlPlane{}
			tcp.Spec.ControlPlane.Deployment.Probes = &kamajiv1alpha1.ControlPlaneProbes{
				Readiness: &kamajiv1alpha1.ProbeSpec{PeriodSeconds: pointer.To(int32(20))},
			}

			podSpec := &corev1.PodSpec{}
			d.buildScheduler(podSpec, tcp)

			c := containerByName(podSpec, "kube-scheduler")
			Expect(c.ReadinessProbe.PeriodSeconds).To(Equal(int32(20)))
		})

		It("leaves the kube-apiserver probes unchanged (regression guard)", func() {
			podSpec := &corev1.PodSpec{}
			tcp := kamajiv1alpha1.TenantControlPlane{}
			tcp.Spec.NetworkProfile.Port = 6443
			d.buildKubeAPIServer(podSpec, tcp, "")

			c := containerByName(podSpec, "kube-apiserver")
			Expect(c.LivenessProbe.HTTPGet.Path).To(Equal("/livez"))
			Expect(c.ReadinessProbe.HTTPGet.Path).To(Equal("/readyz"))
			Expect(c.StartupProbe.HTTPGet.Path).To(Equal("/livez"))
			Expect(c.ReadinessProbe.HTTPGet.Port.IntValue()).To(Equal(6443))
		})
	})

	Describe("control plane extra env vars", func() {
		containerByName := func(spec *corev1.PodSpec, name string) corev1.Container {
			for _, c := range spec.Containers {
				if c.Name == name {
					return c
				}
			}
			Fail("container not found: " + name)

			return corev1.Container{}
		}

		buildAll := func(podSpec *corev1.PodSpec, tcp kamajiv1alpha1.TenantControlPlane) {
			d.buildKubeAPIServer(podSpec, tcp, "")
			d.buildControllerManager(podSpec, tcp)
			d.buildScheduler(podSpec, tcp)
		}

		memoryLimit := corev1.EnvVar{
			Name: "GOMEMLIMIT",
			ValueFrom: &corev1.EnvVarSource{
				ResourceFieldRef: &corev1.ResourceFieldSelector{
					ContainerName: "kube-apiserver",
					Resource:      "limits.memory",
				},
			},
		}

		It("sets no env vars by default", func() {
			podSpec := &corev1.PodSpec{}
			buildAll(podSpec, kamajiv1alpha1.TenantControlPlane{})

			for _, name := range []string{"kube-apiserver", "kube-controller-manager", "kube-scheduler"} {
				Expect(containerByName(podSpec, name).Env).To(BeEmpty())
			}
		})

		It("sets the env vars of each component, including valueFrom", func() {
			tcp := kamajiv1alpha1.TenantControlPlane{}
			tcp.Spec.ControlPlane.Deployment.ExtraEnvVars = &kamajiv1alpha1.ControlPlaneExtraEnvVars{
				APIServer:         []corev1.EnvVar{memoryLimit},
				ControllerManager: []corev1.EnvVar{{Name: "GOGC", Value: "50"}},
			}

			podSpec := &corev1.PodSpec{}
			buildAll(podSpec, tcp)

			Expect(containerByName(podSpec, "kube-apiserver").Env).To(Equal([]corev1.EnvVar{memoryLimit}))
			Expect(containerByName(podSpec, "kube-controller-manager").Env).To(Equal([]corev1.EnvVar{{Name: "GOGC", Value: "50"}}))
			Expect(containerByName(podSpec, "kube-scheduler").Env).To(BeEmpty())
		})

		It("removes the env vars once dropped from the spec", func() {
			tcp := kamajiv1alpha1.TenantControlPlane{}
			tcp.Spec.ControlPlane.Deployment.ExtraEnvVars = &kamajiv1alpha1.ControlPlaneExtraEnvVars{
				APIServer: []corev1.EnvVar{{Name: "GOMEMLIMIT", Value: "3600MiB"}},
				Scheduler: []corev1.EnvVar{{Name: "GOGC", Value: "50"}},
			}

			podSpec := &corev1.PodSpec{}
			buildAll(podSpec, tcp)

			tcp.Spec.ControlPlane.Deployment.ExtraEnvVars.Scheduler = nil
			buildAll(podSpec, tcp)
			Expect(containerByName(podSpec, "kube-apiserver").Env).To(HaveLen(1))
			Expect(containerByName(podSpec, "kube-scheduler").Env).To(BeEmpty())

			tcp.Spec.ControlPlane.Deployment.ExtraEnvVars = nil
			buildAll(podSpec, tcp)
			Expect(containerByName(podSpec, "kube-apiserver").Env).To(BeEmpty())
		})

		It("does not share the env vars with the TenantControlPlane spec", func() {
			tcp := kamajiv1alpha1.TenantControlPlane{}
			tcp.Spec.ControlPlane.Deployment.ExtraEnvVars = &kamajiv1alpha1.ControlPlaneExtraEnvVars{
				APIServer: []corev1.EnvVar{memoryLimit},
			}

			podSpec := &corev1.PodSpec{}
			buildAll(podSpec, tcp)

			_, index := utilities.HasNamedContainer(podSpec.Containers, "kube-apiserver")
			podSpec.Containers[index].Env[0].ValueFrom.ResourceFieldRef.ContainerName = "mutated"

			Expect(tcp.Spec.ControlPlane.Deployment.ExtraEnvVars.APIServer[0].ValueFrom.ResourceFieldRef.ContainerName).To(Equal("kube-apiserver"))
		})
	})

	Describe("ServiceAccount", func() {
		It("should default to 'default' SA with nil automount", func() {
			podSpec := &corev1.PodSpec{}
			tcp := kamajiv1alpha1.TenantControlPlane{}
			d.setServiceAccount(podSpec, tcp)
			Expect(podSpec.ServiceAccountName).To(Equal("default"))
			Expect(podSpec.AutomountServiceAccountToken).To(BeNil())
		})

		It("should set a custom SA name with nil automount", func() {
			podSpec := &corev1.PodSpec{}
			tcp := kamajiv1alpha1.TenantControlPlane{}
			tcp.Spec.ControlPlane.Deployment.ServiceAccountName = "custom-sa"
			d.setServiceAccount(podSpec, tcp)
			Expect(podSpec.ServiceAccountName).To(Equal("custom-sa"))
			Expect(podSpec.AutomountServiceAccountToken).To(BeNil())
		})

		It("should enable automount when AutomountServiceAccountToken is true", func() {
			podSpec := &corev1.PodSpec{}
			tcp := kamajiv1alpha1.TenantControlPlane{}
			tcp.Spec.ControlPlane.Deployment.AutomountServiceAccountToken = pointer.To(true)
			d.setServiceAccount(podSpec, tcp)
			Expect(podSpec.ServiceAccountName).To(Equal("default"))
			Expect(podSpec.AutomountServiceAccountToken).ToNot(BeNil())
			Expect(*podSpec.AutomountServiceAccountToken).To(BeTrue())
		})

		It("should disable automount when AutomountServiceAccountToken is false", func() {
			podSpec := &corev1.PodSpec{}
			tcp := kamajiv1alpha1.TenantControlPlane{}
			tcp.Spec.ControlPlane.Deployment.AutomountServiceAccountToken = pointer.To(false)
			tcp.Spec.ControlPlane.Deployment.ServiceAccountName = "another-sa"
			d.setServiceAccount(podSpec, tcp)
			Expect(podSpec.ServiceAccountName).To(Equal("another-sa"))
			Expect(podSpec.AutomountServiceAccountToken).ToNot(BeNil())
			Expect(*podSpec.AutomountServiceAccountToken).To(BeFalse())
		})
	})

	Describe("rollout strategy", func() {
		It("defaults to a blue/green rollout: maxSurge 100%, maxUnavailable 0", func() {
			var spec appsv1.DeploymentSpec
			d.setStrategy(&spec, kamajiv1alpha1.TenantControlPlane{})

			Expect(spec.Strategy.RollingUpdate).ToNot(BeNil())
			Expect(spec.Strategy.RollingUpdate.MaxSurge).To(HaveValue(Equal(intstr.FromString("100%"))))
			Expect(spec.Strategy.RollingUpdate.MaxUnavailable).To(HaveValue(Equal(intstr.FromInt32(0))))
		})

		It("keeps the rolling update values set in the TenantControlPlane", func() {
			maxSurge, maxUnavailable := intstr.FromInt32(1), intstr.FromInt32(1)
			tcp := kamajiv1alpha1.TenantControlPlane{}
			tcp.Spec.ControlPlane.Deployment.Strategy.RollingUpdate = &appsv1.RollingUpdateDeployment{
				MaxSurge:       &maxSurge,
				MaxUnavailable: &maxUnavailable,
			}

			var spec appsv1.DeploymentSpec
			d.setStrategy(&spec, tcp)

			Expect(spec.Strategy.RollingUpdate.MaxSurge).To(HaveValue(Equal(maxSurge)))
			Expect(spec.Strategy.RollingUpdate.MaxUnavailable).To(HaveValue(Equal(maxUnavailable)))
		})
	})

	Describe("Kine container image override", func() {
		var tcp kamajiv1alpha1.TenantControlPlane
		BeforeEach(func() {
			d.KineContainerImage = "rancher/kine:v0.11.0"
			d.DataStore = kamajiv1alpha1.DataStore{
				Spec: kamajiv1alpha1.DataStoreSpec{
					Driver: kamajiv1alpha1.KinePostgreSQLDriver,
				},
			}
			tcp = kamajiv1alpha1.TenantControlPlane{}
			tcp.Status.Storage = kamajiv1alpha1.StorageStatus{
				Config: kamajiv1alpha1.DataStoreConfigStatus{
					SecretName: "test-secret",
				},
			}
		})

		It("should use default kine image when not overridden", func() {
			podSpec := &corev1.PodSpec{}
			tcp.Spec.ControlPlane.Deployment.AdditionalContainers = []corev1.Container{}

			d.setAdditionalContainers(podSpec, tcp)
			d.buildKine(podSpec, tcp)

			found, index := utilities.HasNamedContainer(podSpec.Containers, "kine")
			Expect(found).To(BeTrue())
			Expect(podSpec.Containers[index].Image).To(Equal("rancher/kine:v0.11.0"))
		})

		It("should let kine migrate the schema of the existing tables", func() {
			podSpec := &corev1.PodSpec{}

			d.buildKine(podSpec, tcp)

			found, index := utilities.HasNamedContainer(podSpec.Containers, "kine")
			Expect(found).To(BeTrue())
			Expect(podSpec.Containers[index].Env).To(ContainElement(corev1.EnvVar{Name: "KINE_SCHEMA_MIGRATION", Value: "2"}))
		})

		It("should not restart an existing deployment with the Recreate strategy to migrate the schema", func() {
			tcp.Spec.ControlPlane.Deployment.Strategy.Type = appsv1.RecreateDeploymentStrategyType
			podSpec := &corev1.PodSpec{
				Containers: []corev1.Container{
					{Name: "kube-apiserver"},
					{Name: "kine", Image: "rancher/kine:v0.10.0", Env: []corev1.EnvVar{{Name: "GODEBUG", Value: "x509ignoreCN=0"}}},
				},
			}

			d.setAdditionalContainers(podSpec, tcp)
			d.buildKine(podSpec, tcp)

			found, index := utilities.HasNamedContainer(podSpec.Containers, "kine")
			Expect(found).To(BeTrue())
			Expect(podSpec.Containers[index].Env).To(Equal([]corev1.EnvVar{{Name: "GODEBUG", Value: "x509ignoreCN=0"}}))
		})

		It("should keep the schema migration of a new deployment with the Recreate strategy", func() {
			tcp.Spec.ControlPlane.Deployment.Strategy.Type = appsv1.RecreateDeploymentStrategyType
			podSpec := &corev1.PodSpec{Containers: []corev1.Container{{Name: "kube-apiserver"}}}

			for range 2 {
				d.setAdditionalContainers(podSpec, tcp)
				d.buildKine(podSpec, tcp)

				found, index := utilities.HasNamedContainer(podSpec.Containers, "kine")
				Expect(found).To(BeTrue())
				Expect(podSpec.Containers[index].Env).To(ContainElement(corev1.EnvVar{Name: "KINE_SCHEMA_MIGRATION", Value: "2"}))
			}
		})

		It("should let the user upgrade kine with the Recreate strategy via additionalContainers", func() {
			migration := corev1.EnvVar{Name: "KINE_SCHEMA_MIGRATION", Value: "2"}
			tcp.Spec.ControlPlane.Deployment.Strategy.Type = appsv1.RecreateDeploymentStrategyType
			tcp.Spec.ControlPlane.Deployment.AdditionalContainers = []corev1.Container{
				{Name: "kine", Image: "rancher/kine:v0.12.0", Env: []corev1.EnvVar{migration}},
			}
			podSpec := &corev1.PodSpec{
				Containers: []corev1.Container{
					{Name: "kube-apiserver"},
					{Name: "kine", Image: "rancher/kine:v0.10.0"},
				},
			}

			d.setAdditionalContainers(podSpec, tcp)
			d.buildKine(podSpec, tcp)

			found, index := utilities.HasNamedContainer(podSpec.Containers, "kine")
			Expect(found).To(BeTrue())
			Expect(podSpec.Containers[index].Image).To(Equal("rancher/kine:v0.12.0"))
			Expect(podSpec.Containers[index].Env).To(ContainElement(migration))
		})

		It("should use custom kine image when overridden via additionalContainers", func() {
			podSpec := &corev1.PodSpec{}
			tcp.Spec.ControlPlane.Deployment.AdditionalContainers = []corev1.Container{
				{
					Name:  "kine",
					Image: "my-custom-kine:v1.0.0",
				},
			}

			d.setAdditionalContainers(podSpec, tcp)
			d.buildKine(podSpec, tcp)

			found, index := utilities.HasNamedContainer(podSpec.Containers, "kine")
			Expect(found).To(BeTrue())
			Expect(podSpec.Containers[index].Image).To(Equal("my-custom-kine:v1.0.0"))
		})

		It("should preserve custom kine container image when set via additionalContainers", func() {
			podSpec := &corev1.PodSpec{}
			tcp.Spec.ControlPlane.Deployment.AdditionalContainers = []corev1.Container{
				{
					Name:  "kine",
					Image: "custom-kine:latest",
				},
			}

			d.setAdditionalContainers(podSpec, tcp)
			d.buildKine(podSpec, tcp)

			found, index := utilities.HasNamedContainer(podSpec.Containers, "kine")
			Expect(found).To(BeTrue())
			Expect(podSpec.Containers[index].Image).To(Equal("custom-kine:latest"))
		})

		It("should replace the kine image of an existing deployment when the default changes", func() {
			d.DataStore.Spec.TLSConfig = &kamajiv1alpha1.TLSConfig{}
			podSpec := &corev1.PodSpec{
				InitContainers: []corev1.Container{{Name: "chmod", Image: "rancher/kine:v0.10.0"}},
				Containers: []corev1.Container{
					{Name: "kube-apiserver"},
					{Name: "kine", Image: "rancher/kine:v0.10.0"},
				},
			}

			d.setInitContainers(podSpec, tcp)
			d.setAdditionalContainers(podSpec, tcp)
			d.buildKine(podSpec, tcp)

			found, index := utilities.HasNamedContainer(podSpec.Containers, "kine")
			Expect(found).To(BeTrue())
			Expect(podSpec.Containers[index].Image).To(Equal("rancher/kine:v0.11.0"))
			found, index = utilities.HasNamedContainer(podSpec.InitContainers, "chmod")
			Expect(found).To(BeTrue())
			Expect(podSpec.InitContainers[index].Image).To(Equal("rancher/kine:v0.11.0"))
		})

		It("should keep the kine image of an existing deployment with the Recreate strategy", func() {
			d.DataStore.Spec.TLSConfig = &kamajiv1alpha1.TLSConfig{}
			tcp.Spec.ControlPlane.Deployment.Strategy.Type = appsv1.RecreateDeploymentStrategyType
			podSpec := &corev1.PodSpec{
				InitContainers: []corev1.Container{{Name: "chmod", Image: "rancher/kine:v0.10.0"}},
				Containers: []corev1.Container{
					{Name: "kube-apiserver"},
					{Name: "kine", Image: "rancher/kine:v0.10.0"},
				},
			}

			d.setInitContainers(podSpec, tcp)
			d.setAdditionalContainers(podSpec, tcp)
			d.buildKine(podSpec, tcp)

			found, index := utilities.HasNamedContainer(podSpec.Containers, "kine")
			Expect(found).To(BeTrue())
			Expect(podSpec.Containers[index].Image).To(Equal("rancher/kine:v0.10.0"))
			found, index = utilities.HasNamedContainer(podSpec.InitContainers, "chmod")
			Expect(found).To(BeTrue())
			Expect(podSpec.InitContainers[index].Image).To(Equal("rancher/kine:v0.10.0"))
		})

		It("should keep the custom kine image of an existing deployment when the default changes", func() {
			d.DataStore.Spec.TLSConfig = &kamajiv1alpha1.TLSConfig{}
			tcp.Spec.ControlPlane.Deployment.AdditionalContainers = []corev1.Container{
				{Name: "kine", Image: "custom-kine:latest"},
			}
			podSpec := &corev1.PodSpec{}

			d.setInitContainers(podSpec, tcp)
			d.setAdditionalContainers(podSpec, tcp)
			d.buildKine(podSpec, tcp)

			d.KineContainerImage = "rancher/kine:v0.12.0"
			d.setInitContainers(podSpec, tcp)
			d.setAdditionalContainers(podSpec, tcp)
			d.buildKine(podSpec, tcp)

			found, index := utilities.HasNamedContainer(podSpec.Containers, "kine")
			Expect(found).To(BeTrue())
			Expect(podSpec.Containers[index].Image).To(Equal("custom-kine:latest"))
			found, index = utilities.HasNamedContainer(podSpec.InitContainers, "chmod")
			Expect(found).To(BeTrue())
			Expect(podSpec.InitContainers[index].Image).To(Equal("rancher/kine:v0.12.0"))
		})
	})

	Describe("component network flags", func() {
		containerByName := func(spec *corev1.PodSpec, name string) corev1.Container {
			for _, c := range spec.Containers {
				if c.Name == name {
					return c
				}
			}
			Fail("container not found: " + name)

			return corev1.Container{}
		}

		It("defaults the scheduler bind-address to the IPv6 wildcard", func() {
			podSpec := &corev1.PodSpec{}
			d.buildScheduler(podSpec, kamajiv1alpha1.TenantControlPlane{})

			Expect(containerByName(podSpec, "kube-scheduler").Args).To(ContainElement("--bind-address=::"))
		})

		It("defaults the controller-manager bind-address to the IPv6 wildcard", func() {
			podSpec := &corev1.PodSpec{}
			d.buildControllerManager(podSpec, kamajiv1alpha1.TenantControlPlane{})

			Expect(containerByName(podSpec, "kube-controller-manager").Args).To(ContainElement("--bind-address=::"))
		})

		It("lets scheduler extraArgs override the bind-address", func() {
			tcp := kamajiv1alpha1.TenantControlPlane{}
			tcp.Spec.ControlPlane.Deployment.ExtraArgs = &kamajiv1alpha1.ControlPlaneExtraArgs{
				Scheduler: []string{"--bind-address=0.0.0.0"},
			}

			podSpec := &corev1.PodSpec{}
			d.buildScheduler(podSpec, tcp)

			args := containerByName(podSpec, "kube-scheduler").Args
			Expect(args).To(ContainElement("--bind-address=0.0.0.0"))
			Expect(args).ToNot(ContainElement("--bind-address=::"))
		})

		It("sets per-family node CIDR masks for a dual-stack pod network", func() {
			tcp := kamajiv1alpha1.TenantControlPlane{}
			tcp.Spec.NetworkProfile.PodCIDRs = []string{"10.244.0.0/16", "fd00::/64"}

			podSpec := &corev1.PodSpec{}
			d.buildControllerManager(podSpec, tcp)

			args := containerByName(podSpec, "kube-controller-manager").Args
			Expect(args).To(ContainElement("--node-cidr-mask-size-ipv4=24"))
			Expect(args).To(ContainElement("--node-cidr-mask-size-ipv6=64"))
		})

		It("omits per-family node CIDR masks for a single-stack pod network", func() {
			tcp := kamajiv1alpha1.TenantControlPlane{}
			tcp.Spec.NetworkProfile.PodCIDRs = []string{"10.244.0.0/16"}

			podSpec := &corev1.PodSpec{}
			d.buildControllerManager(podSpec, tcp)

			args := containerByName(podSpec, "kube-controller-manager").Args
			Expect(args).ToNot(ContainElement("--node-cidr-mask-size-ipv4=24"))
			Expect(args).ToNot(ContainElement("--node-cidr-mask-size-ipv6=64"))
		})
	})
})
