// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package datastore

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
)

// TestNATSMigrateCreatesTargetBucket checks that a migration works when the target DataStore
// has no bucket for the tenant yet, which is the case on the first migration and after
// the cleanup-prior-migration annotation dropped it.
//
// Opt-in only (needs Docker): KAMAJI_NATS_MIGRATE_IT=1 go test ./internal/datastore/ -run TestNATSMigrate -v.
func TestNATSMigrateCreatesTargetBucket(t *testing.T) {
	if os.Getenv("KAMAJI_NATS_MIGRATE_IT") == "" {
		t.Skip("set KAMAJI_NATS_MIGRATE_IT=1 to run (spins up real NATS containers via Docker)")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	testNATSMigrateCreatesTargetBucket(ctx, t, startNATS(ctx, t), startNATS(ctx, t))
}

func testNATSMigrateCreatesTargetBucket(ctx context.Context, t *testing.T, source, target *NATSConnection) {
	t.Helper()

	tcp := kamajiv1alpha1.TenantControlPlane{}
	tcp.Status.Storage.Setup.Schema = "tenant"

	if err := source.CreateDB(ctx, "tenant"); err != nil {
		t.Fatalf("create source bucket: %v", err)
	}

	sourceKv, err := source.js.KeyValue("tenant")
	if err != nil {
		t.Fatalf("source bucket: %v", err)
	}

	if _, err = sourceKv.Put("registry.test", []byte("migrated")); err != nil {
		t.Fatalf("put source key: %v", err)
	}

	if exists, _ := target.DBExists(ctx, "tenant"); exists {
		t.Fatalf("target bucket must not exist before the migration")
	}

	if err = source.Migrate(ctx, tcp, target); err != nil {
		t.Fatalf("Migrate to a target without the bucket: %v", err)
	}

	assertNATSValue(t, target, "registry.test", "migrated")

	// cleanup-prior-migration deletes the target bucket before migrating again.
	if err = target.DeleteDB(ctx, "tenant"); err != nil {
		t.Fatalf("delete target bucket: %v", err)
	}

	if err = source.Migrate(ctx, tcp, target); err != nil {
		t.Fatalf("Migrate after the target bucket was deleted: %v", err)
	}

	assertNATSValue(t, target, "registry.test", "migrated")
}

// TestNATSBucketMatchesKine checks that new and pre-existing buckets end up with the
// configuration kine requires: creating them again with it, as kine does, must succeed.
//
// Opt-in only (needs Docker): KAMAJI_NATS_MIGRATE_IT=1 go test ./internal/datastore/ -run TestNATSBucket -v.
func TestNATSBucketMatchesKine(t *testing.T) {
	if os.Getenv("KAMAJI_NATS_MIGRATE_IT") == "" {
		t.Skip("set KAMAJI_NATS_MIGRATE_IT=1 to run (spins up real NATS containers via Docker)")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	conn := startNATS(ctx, t)
	createAsKine := func(bucket string) error {
		_, err := conn.js.AddStream(&nats.StreamConfig{
			Name:              "KV_" + bucket,
			Description:       "Holds kine key/values",
			Subjects:          []string{"$KV." + bucket + ".>"},
			MaxMsgsPerSubject: 10,
			MaxBytes:          -1,
			MaxMsgSize:        -1,
			MaxMsgs:           -1,
			MaxConsumers:      -1,
			Storage:           nats.FileStorage,
			Replicas:          1,
			Discard:           nats.DiscardNew,
			Duplicates:        2 * time.Minute,
			AllowRollup:       true,
			DenyDelete:        true,
			AllowDirect:       true,
		})

		return err
	}

	if err := conn.CreateDB(ctx, "fresh"); err != nil {
		t.Fatalf("CreateDB: %v", err)
	}

	if err := createAsKine("fresh"); err != nil {
		t.Fatalf("new bucket rejected: %v", err)
	}

	// The bucket as created by Kamaji before the configuration was aligned with kine.
	kv, err := conn.js.CreateKeyValue(&nats.KeyValueConfig{Bucket: "tenant"})
	if err != nil {
		t.Fatalf("create legacy bucket: %v", err)
	}

	if _, err = kv.Put("registry.test", []byte("kept")); err != nil {
		t.Fatalf("put: %v", err)
	}

	if err = createAsKine("tenant"); err == nil {
		t.Fatalf("legacy bucket must be rejected before AlignDB")
	}

	for range 2 {
		if err = conn.AlignDB(ctx, "tenant"); err != nil {
			t.Fatalf("AlignDB: %v", err)
		}
	}

	if err = createAsKine("tenant"); err != nil {
		t.Fatalf("aligned bucket rejected: %v", err)
	}

	assertNATSValue(t, conn, "registry.test", "kept")
}

func assertNATSValue(t *testing.T, conn *NATSConnection, key, want string) {
	t.Helper()

	kv, err := conn.js.KeyValue("tenant")
	if err != nil {
		t.Fatalf("target bucket: %v", err)
	}

	entry, err := kv.Get(key)
	if err != nil {
		t.Fatalf("get %q: %v", key, err)
	}

	if got := string(entry.Value()); got != want {
		t.Fatalf("value of %q = %q, want %q", key, got, want)
	}
}

func startNATS(ctx context.Context, t *testing.T) *NATSConnection {
	t.Helper()

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        "nats:2-alpine",
			Cmd:          []string{"-js"},
			ExposedPorts: []string{"4222/tcp"},
			WaitingFor:   wait.ForLog("Server is ready").WithStartupTimeout(90 * time.Second),
		},
		Started: true,
	})
	if err != nil {
		t.Fatalf("start nats container: %v", err)
	}

	t.Cleanup(func() {
		// ctx is cancelled by this point (the test's defer cancel() already ran), so
		// WithoutCancel carries it forward without letting that abort the termination call.
		_ = container.Terminate(context.WithoutCancel(ctx))
	})

	host, err := container.Host(ctx)
	if err != nil {
		t.Fatalf("container host: %v", err)
	}

	port, err := container.MappedPort(ctx, "4222/tcp")
	if err != nil {
		t.Fatalf("container mapped port: %v", err)
	}

	conn, err := NewNATSConnection(ConnectionConfig{
		Endpoints: []ConnectionEndpoint{{Host: host, Port: int(port.Num())}},
	})
	if err != nil {
		t.Fatalf("NewNATSConnection: %v", err)
	}

	t.Cleanup(func() { _ = conn.Close() })

	return conn
}
