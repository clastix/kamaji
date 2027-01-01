// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package datastore

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/go-pg/pg/v10"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
)

// TestPostgreSQLMigrateAlignsSequence checks that the rows written after a migration get an id greater
// than the migrated ones. kine uses the id as the revision, and reads the row with the greatest id of
// each key: a write getting a lower one is accepted, but never returned.
//
// Opt-in only (needs Docker): KAMAJI_POSTGRESQL_MIGRATE_IT=1 go test ./internal/datastore/ -run TestPostgreSQLMigrate -v.
func TestPostgreSQLMigrateAlignsSequence(t *testing.T) {
	if os.Getenv("KAMAJI_POSTGRESQL_MIGRATE_IT") == "" {
		t.Skip("set KAMAJI_POSTGRESQL_MIGRATE_IT=1 to run (spins up real PostgreSQL containers via Docker)")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	source, target := startPostgreSQL(ctx, t), startPostgreSQL(ctx, t)

	tcp := kamajiv1alpha1.TenantControlPlane{}
	tcp.Status.Storage.Setup.Schema = "tenant"

	if err := source.CreateDB(ctx, "tenant"); err != nil {
		t.Fatalf("create source database: %v", err)
	}

	sourceDB := source.switchDatabaseFn("tenant")
	defer sourceDB.Close()

	mustExecPostgreSQL(ctx, t, sourceDB, `CREATE TABLE kine (
		id SERIAL PRIMARY KEY,
		name VARCHAR(630),
		created INTEGER,
		deleted INTEGER,
		create_revision INTEGER,
		prev_revision INTEGER,
		lease INTEGER,
		value bytea,
		old_value bytea
	)`)

	targetDB := target.switchDatabaseFn("tenant")
	defer targetDB.Close()

	const insert = "INSERT INTO kine (name, value) VALUES ('/registry/test', ?)"

	// The compaction removes the superseded rows: only the latest ones are left to migrate.
	mustExecPostgreSQL(ctx, t, sourceDB, "INSERT INTO kine (id, name, value) VALUES (1000, '/registry/test', 'migrated')")

	if err := source.Migrate(ctx, tcp, target); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	assertLatestKineRow(ctx, t, targetDB, 1000, "migrated")
	mustExecPostgreSQL(ctx, t, targetDB, insert, "updated")
	assertLatestKineRow(ctx, t, targetDB, 1001, "updated")

	// Migrating an empty table to a used target starts the sequence over.
	mustExecPostgreSQL(ctx, t, sourceDB, "TRUNCATE TABLE kine")

	if err := source.Migrate(ctx, tcp, target); err != nil {
		t.Fatalf("Migrate an empty table: %v", err)
	}

	mustExecPostgreSQL(ctx, t, targetDB, insert, "first")
	assertLatestKineRow(ctx, t, targetDB, 1, "first")
}

// TestPostgreSQLMigrateSchema checks that a table created by an old kine is migrated to the schema of the current one:
// kine needs the "C" collation to list the keys, and the revisions can exceed the INTEGER range.
func TestPostgreSQLMigrateSchema(t *testing.T) {
	if os.Getenv("KAMAJI_POSTGRESQL_MIGRATE_IT") == "" {
		t.Skip("set KAMAJI_POSTGRESQL_MIGRATE_IT=1 to run (spins up real PostgreSQL containers via Docker)")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	source, target := startPostgreSQL(ctx, t), startPostgreSQL(ctx, t)

	tcp := kamajiv1alpha1.TenantControlPlane{}
	tcp.Status.Storage.Setup.Schema = "tenant"

	if err := source.CreateDB(ctx, "tenant"); err != nil {
		t.Fatalf("create source database: %v", err)
	}

	sourceDB := source.switchDatabaseFn("tenant")
	defer sourceDB.Close()

	// The schema of kine v0.11.10, the default image before v0.17.10.
	mustExecPostgreSQL(ctx, t, sourceDB, `CREATE TABLE kine (
		id BIGSERIAL PRIMARY KEY,
		name VARCHAR(630),
		created INTEGER,
		deleted INTEGER,
		create_revision BIGINT,
		prev_revision BIGINT,
		lease INTEGER,
		value bytea,
		old_value bytea
	)`)

	const revision = 3_000_000_000

	mustExecPostgreSQL(ctx, t, sourceDB, "INSERT INTO kine (id, name, create_revision, prev_revision, value) VALUES (?0, '/registry/test', ?0, ?0, 'migrated')", revision)

	if err := source.Migrate(ctx, tcp, target); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	targetDB := target.switchDatabaseFn("tenant")
	defer targetDB.Close()

	assertLatestKineRow(ctx, t, targetDB, revision, "migrated")

	var collation string
	if _, err := targetDB.QueryOneContext(ctx, pg.Scan(&collation), "SELECT collation_name FROM information_schema.columns WHERE table_name = 'kine' AND column_name = 'name'"); err != nil {
		t.Fatalf("read the collation: %v", err)
	}

	if collation != "C" {
		t.Fatalf("collation of kine.name = %q, want %q", collation, "C")
	}
}

func assertLatestKineRow(ctx context.Context, t *testing.T, db *pg.DB, wantID int, wantValue string) {
	t.Helper()

	var (
		id    int
		value string
	)

	if _, err := db.QueryOneContext(ctx, pg.Scan(&id, &value), "SELECT id, convert_from(value, 'UTF8') FROM kine WHERE name = '/registry/test' ORDER BY id DESC LIMIT 1"); err != nil {
		t.Fatalf("read the latest row: %v", err)
	}

	if id != wantID || value != wantValue {
		t.Fatalf("latest row = %d %q, want %d %q", id, value, wantID, wantValue)
	}
}

func mustExecPostgreSQL(ctx context.Context, t *testing.T, db *pg.DB, query string, params ...any) {
	t.Helper()

	if _, err := db.ExecContext(ctx, query, params...); err != nil {
		t.Fatalf("exec %q: %v", query, err)
	}
}

func startPostgreSQL(ctx context.Context, t *testing.T) *PostgreSQLConnection {
	t.Helper()

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        "postgres:17-alpine",
			ExposedPorts: []string{"5432/tcp"},
			Env:          map[string]string{"POSTGRES_PASSWORD": "root"},
			WaitingFor:   wait.ForLog("database system is ready to accept connections").WithOccurrence(2).WithStartupTimeout(90 * time.Second),
		},
		Started: true,
	})
	if err != nil {
		t.Fatalf("start postgresql container: %v", err)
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

	port, err := container.MappedPort(ctx, "5432/tcp")
	if err != nil {
		t.Fatalf("container mapped port: %v", err)
	}

	conn, err := NewPostgreSQLConnection(ConnectionConfig{
		User:      "postgres",
		Password:  "root",
		Endpoints: []ConnectionEndpoint{{Host: host, Port: int(port.Num())}},
	})
	if err != nil {
		t.Fatalf("NewPostgreSQLConnection: %v", err)
	}

	t.Cleanup(func() { _ = conn.Close() })

	return conn.(*PostgreSQLConnection) //nolint:forcetypeassert
}
