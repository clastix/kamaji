// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package controllers

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-logr/logr"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/controller-runtime/pkg/event"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
	"github.com/clastix/kamaji/internal/resources/konnectivity"
)

// TestKonnectivityAgentWatchesDeployment checks that creating or deleting the agent
// Deployment triggers a reconcile, so Deployment mode heals without waiting for the
// next TenantControlPlane event or cache resync.
//
// Reconciles are counted through GetTenantControlPlaneFunc, which returns a
// TenantControlPlane without Konnectivity so Reconcile stops right after the call.
func TestKonnectivityAgentWatchesDeployment(t *testing.T) {
	testEnv := &envtest.Environment{}

	cfg, err := testEnv.Start()
	if err != nil {
		t.Fatalf("unable to start envtest: %v", err)
	}

	t.Cleanup(func() {
		if err := testEnv.Stop(); err != nil {
			t.Errorf("unable to stop envtest: %v", err)
		}
	})

	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme:  scheme.Scheme,
		Metrics: metricsserver.Options{BindAddress: "0"},
	})
	if err != nil {
		t.Fatalf("unable to create manager: %v", err)
	}

	var reconciles atomic.Int32

	agent := &KonnectivityAgent{
		Logger: logr.Discard(),
		GetTenantControlPlaneFunc: func() (*kamajiv1alpha1.TenantControlPlane, error) {
			reconciles.Add(1)

			return &kamajiv1alpha1.TenantControlPlane{}, nil
		},
		TriggerChannel: make(chan event.GenericEvent),
		ControllerName: "konnectivity-watch-test",
	}
	if err = agent.SetupWithManager(mgr); err != nil {
		t.Fatalf("unable to set up the konnectivity controller: %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	mgrErr := make(chan error, 1)

	go func() { mgrErr <- mgr.Start(ctx) }()

	t.Cleanup(func() {
		cancel()

		if err := <-mgrErr; err != nil {
			t.Errorf("manager exited with an error: %v", err)
		}
	})

	if !mgr.GetCache().WaitForCacheSync(ctx) {
		t.Fatal("the manager cache did not sync")
	}

	c, err := client.New(cfg, client.Options{Scheme: scheme.Scheme})
	if err != nil {
		t.Fatalf("unable to create client: %v", err)
	}

	before := reconciles.Load()

	if err = c.Create(ctx, agentLikeDeployment("unrelated")); err != nil {
		t.Fatalf("unable to create the unrelated Deployment: %v", err)
	}

	time.Sleep(time.Second)

	if got := reconciles.Load(); got != before {
		t.Fatalf("a Deployment with another name triggered %d reconciles, expected none", got-before)
	}

	agentDeployment := agentLikeDeployment(konnectivity.AgentName)

	if err = c.Create(ctx, agentDeployment); err != nil {
		t.Fatalf("unable to create the agent Deployment: %v", err)
	}

	afterCreate := waitForReconcile(t, &reconciles, before, "creating the agent Deployment")

	if err = c.Delete(ctx, agentDeployment); err != nil {
		t.Fatalf("unable to delete the agent Deployment: %v", err)
	}

	waitForReconcile(t, &reconciles, afterCreate, "deleting the agent Deployment")
}

// waitForReconcile waits until the reconcile count passes after, and returns it.
func waitForReconcile(t *testing.T, reconciles *atomic.Int32, after int32, action string) int32 {
	t.Helper()

	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if got := reconciles.Load(); got > after {
			return got
		}
	}

	t.Fatalf("%s did not trigger a reconcile", action)

	return 0
}

func agentLikeDeployment(name string) *appsv1.Deployment {
	labels := map[string]string{"k8s-app": name}

	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: konnectivity.AgentNamespace},
		Spec: appsv1.DeploymentSpec{
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{Name: "agent", Image: "registry.k8s.io/pause:3.10"}},
				},
			},
		},
	}
}
