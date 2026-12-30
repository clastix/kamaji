// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package datastore

import (
	"context"
	"errors"
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
	"github.com/clastix/kamaji/controllers/finalizers"
	internaldatastore "github.com/clastix/kamaji/internal/datastore"
	"github.com/clastix/kamaji/internal/resources"
)

// recordingConnection reports that the user and the database exist, and records their removal.
type recordingConnection struct {
	internaldatastore.Connection
	deletedUsers []string
	deletedDBs   []string
	deleteErr    error
}

func (c *recordingConnection) UserExists(context.Context, string) (bool, error) { return true, nil }

func (c *recordingConnection) DBExists(context.Context, string) (bool, error) { return true, nil }

func (c *recordingConnection) GrantPrivilegesExists(context.Context, string, string) (bool, error) {
	return false, nil
}

func (c *recordingConnection) DeleteUser(_ context.Context, user string) error {
	if c.deleteErr != nil {
		return c.deleteErr
	}

	c.deletedUsers = append(c.deletedUsers, user)

	return nil
}

func (c *recordingConnection) DeleteDB(_ context.Context, dbName string) error {
	c.deletedDBs = append(c.deletedDBs, dbName)

	return nil
}

func TestConfigRecordsEveryUsedDataStoreInStatus(t *testing.T) {
	tcp := &kamajiv1alpha1.TenantControlPlane{
		ObjectMeta: metav1.ObjectMeta{Name: "tcp", Namespace: "default"},
	}
	tcp.Status.Storage.UsedDataStores = []string{"old-ds"}

	primary := &Config{
		DataStore: kamajiv1alpha1.DataStore{ObjectMeta: metav1.ObjectMeta{Name: "new-ds"}},
		resource:  &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "tcp-datastore-config"}},
	}
	override := &Config{
		DataStore:  kamajiv1alpha1.DataStore{ObjectMeta: metav1.ObjectMeta{Name: "events-ds"}},
		IsOverride: true,
	}

	if !override.ShouldStatusBeUpdated(context.Background(), tcp) {
		t.Fatal("an override DataStore missing from the history must update the status")
	}

	for _, config := range []*Config{primary, override, primary} {
		if err := config.UpdateTenantControlPlaneStatus(context.Background(), tcp); err != nil {
			t.Fatalf("UpdateTenantControlPlaneStatus() = %v, want nil", err)
		}
	}

	want := []string{"old-ds", "new-ds", "events-ds"}
	if !slices.Equal(tcp.Status.Storage.UsedDataStores, want) {
		t.Fatalf("UsedDataStores = %v, want %v", tcp.Status.Storage.UsedDataStores, want)
	}

	if tcp.Status.Storage.DataStoreName != "new-ds" {
		t.Fatalf("DataStoreName = %q, want %q", tcp.Status.Storage.DataStoreName, "new-ds")
	}

	if override.ShouldStatusBeUpdated(context.Background(), tcp) {
		t.Fatal("an override DataStore recorded in the history must not update the status")
	}
}

func newCleanupFixture(t *testing.T) (*kamajiv1alpha1.TenantControlPlane, client.Client) {
	t.Helper()

	scheme := runtime.NewScheme()
	if err := kamajiv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	tcp := &kamajiv1alpha1.TenantControlPlane{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "tcp",
			Namespace:  "default",
			Finalizers: []string{finalizers.DatastoreFinalizer},
		},
	}
	tcp.Status.Storage.Config.SecretName = "tcp-datastore-config"

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "tcp-datastore-config", Namespace: "default"},
		Data: map[string][]byte{
			"DB_SCHEMA":   []byte("schema"),
			"DB_USER":     []byte("user"),
			"DB_PASSWORD": []byte("password"),
		},
	}

	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tcp, secret).Build()

	return tcp, c
}

func runDeletion(t *testing.T, tcp *kamajiv1alpha1.TenantControlPlane, handlers []resources.DeletableResource) error {
	t.Helper()

	for _, handler := range handlers {
		if err := resources.HandleDeletion(context.Background(), handler, tcp); err != nil {
			return err
		}
	}

	return nil
}

func cleanupHandlers(c client.Client, connections map[string]*recordingConnection) []resources.DeletableResource {
	handlers := make([]resources.DeletableResource, 0, len(connections)+2)
	for _, name := range []string{"old-ds", "new-ds"} {
		handlers = append(handlers, &Setup{
			Client:               c,
			Connection:           connections[name],
			DataStore:            kamajiv1alpha1.DataStore{ObjectMeta: metav1.ObjectMeta{Name: name}},
			SkipFinalizerRemoval: true,
		})
	}

	return append(handlers, &Config{Client: c}, &Finalizer{Client: c})
}

func TestCleanupDeletesTheTenantOnEveryDataStoreBeforeRemovingTheFinalizer(t *testing.T) {
	tcp, c := newCleanupFixture(t)
	oldDS, newDS := &recordingConnection{}, &recordingConnection{}

	if err := runDeletion(t, tcp, cleanupHandlers(c, map[string]*recordingConnection{"old-ds": oldDS, "new-ds": newDS})); err != nil {
		t.Fatalf("clean-up = %v, want nil", err)
	}

	for name, connection := range map[string]*recordingConnection{"old-ds": oldDS, "new-ds": newDS} {
		if !slices.Equal(connection.deletedUsers, []string{"user"}) {
			t.Fatalf("%s deleted users = %v, want [user]", name, connection.deletedUsers)
		}

		if !slices.Equal(connection.deletedDBs, []string{"schema"}) {
			t.Fatalf("%s deleted databases = %v, want [schema]", name, connection.deletedDBs)
		}
	}

	var stored kamajiv1alpha1.TenantControlPlane
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "default", Name: "tcp"}, &stored); err != nil {
		t.Fatal(err)
	}

	if slices.Contains(stored.GetFinalizers(), finalizers.DatastoreFinalizer) {
		t.Fatal("the datastore finalizer must be removed once every DataStore is cleaned up")
	}
}

func TestCleanupKeepsTheFinalizerWhenADataStoreCleanupFails(t *testing.T) {
	tcp, c := newCleanupFixture(t)
	oldDS, newDS := &recordingConnection{}, &recordingConnection{deleteErr: errors.New("connection refused")}

	err := runDeletion(t, tcp, cleanupHandlers(c, map[string]*recordingConnection{"old-ds": oldDS, "new-ds": newDS}))
	if err == nil {
		t.Fatal("clean-up = nil, want the DataStore deletion error")
	}

	var stored kamajiv1alpha1.TenantControlPlane
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "default", Name: "tcp"}, &stored); err != nil {
		t.Fatal(err)
	}

	if !slices.Contains(stored.GetFinalizers(), finalizers.DatastoreFinalizer) {
		t.Fatal("the datastore finalizer must stay when a DataStore clean-up failed")
	}
}
