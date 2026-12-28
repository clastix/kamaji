// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package datastore

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	"github.com/go-pg/pg/v10"
	"github.com/go-pg/pg/v10/types"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
	"github.com/clastix/kamaji/internal/datastore/errors"
)

const (
	// Every statement below is a constant: no caller-controlled text is ever
	// formatted into the query string, since go-pg expands the `?` placeholders
	// against the string it is handed and would happily consume a `?` smuggled
	// in through a database or role name. Identifiers cannot be sent as
	// protocol-level parameters, so they travel as postgresqlIdent parameters,
	// which are quoted while being appended; plain values are regular bind
	// parameters.
	postgresqlFetchDBStatement            = "SELECT FROM pg_database WHERE datname = ?"
	postgresqlCreateDBStatement           = `CREATE DATABASE ?`
	postgresqlUserExists                  = "SELECT 1 FROM pg_roles WHERE rolname = ?"
	postgresqlCreateUserStatement         = `CREATE ROLE ? LOGIN PASSWORD ?`
	postgresqlUpdateUserStatement         = `ALTER ROLE ? WITH PASSWORD ?`
	postgresqlShowGrantsStatement         = "SELECT has_database_privilege(rolname, ?, 'create') from pg_roles where rolcanlogin and rolname = ?"
	postgresqlShowOwnershipStatement      = "SELECT 't' FROM pg_catalog.pg_database AS d WHERE d.datname = ? AND pg_catalog.pg_get_userbyid(d.datdba) = ?"
	postgresqlShowTableOwnershipStatement = "SELECT 't' from pg_tables where tableowner = ? AND tablename = ?"
	postgresqlKineTableExistsStatement    = "SELECT 't' FROM pg_tables WHERE schemaname = ? AND tablename  = ?"
	postgresqlGrantPrivilegesStatement    = `GRANT CONNECT, CREATE ON DATABASE ? TO ?`
	postgresqlChangeOwnerStatement        = `ALTER DATABASE ? OWNER TO ?`
	postgresqlChangeTableOwnerStatement   = `ALTER TABLE kine OWNER TO ?`
	postgresqlRevokePrivilegesStatement   = `REVOKE ALL PRIVILEGES ON DATABASE ? FROM ?`
	postgresqlDropRoleStatement           = `DROP ROLE ?`
	postgresqlDropDBStatement             = `DROP DATABASE ? WITH (FORCE)`
	postgresqlAlignKineSequenceStatement  = `SELECT setval(pg_get_serial_sequence('kine', 'id'), COALESCE(MAX(id), 1), MAX(id) IS NOT NULL) FROM kine`
)

type PostgreSQLConnection struct {
	db               *pg.DB
	connection       ConnectionEndpoint
	rootUser         string
	switchDatabaseFn func(dbName string) *pg.DB
}

func (r *PostgreSQLConnection) Migrate(ctx context.Context, tcp kamajiv1alpha1.TenantControlPlane, target Connection) error {
	// Ensuring the connection is working as expected
	if err := target.Check(ctx); err != nil {
		return fmt.Errorf("unable to check target datastore: %w", err)
	}
	// Creating the target schema if it doesn't exist
	if ok, _ := target.DBExists(ctx, tcp.Status.Storage.Setup.Schema); !ok {
		if err := target.CreateDB(ctx, tcp.Status.Storage.Setup.Schema); err != nil {
			return err
		}
	}

	targetConn := target.(*PostgreSQLConnection).switchDatabaseFn(tcp.Status.Storage.Setup.Schema) //nolint:forcetypeassert

	err := targetConn.RunInTransaction(ctx, func(tx *pg.Tx) error {
		for _, stm := range []string{
			`CREATE TABLE IF NOT EXISTS kine (
				id BIGSERIAL PRIMARY KEY,
				name TEXT COLLATE "C",
				created INTEGER,
				deleted INTEGER,
				create_revision BIGINT,
				prev_revision BIGINT,
				lease INTEGER,
				value bytea,
				old_value bytea
			)`,
			`TRUNCATE TABLE kine RESTART IDENTITY`,
			`CREATE INDEX IF NOT EXISTS kine_name_index ON kine (name)`,
			`CREATE INDEX IF NOT EXISTS kine_name_id_index ON kine (name,id)`,
			`CREATE INDEX IF NOT EXISTS kine_id_deleted_index ON kine (id,deleted)`,
			`CREATE INDEX IF NOT EXISTS kine_prev_revision_index ON kine (prev_revision)`,
			`CREATE UNIQUE INDEX IF NOT EXISTS kine_name_prev_revision_uindex ON kine (name, prev_revision)`,
		} {
			if _, err := tx.ExecContext(ctx, stm); err != nil {
				return fmt.Errorf("unable to perform schema creation: %w", err)
			}
		}
		// Dumping the old datastore in a local buffer
		var buf bytes.Buffer

		if _, err := r.switchDatabaseFn(tcp.Status.Storage.Setup.Schema).WithContext(ctx).CopyTo(&buf, "COPY kine TO STDOUT"); err != nil {
			return fmt.Errorf("unable to copy from the origin datastore: %w", err)
		}

		if _, err := tx.CopyFrom(&buf, "COPY kine FROM STDIN"); err != nil {
			return fmt.Errorf("unable to copy to the target datastore: %w", err)
		}
		// COPY keeps the row ids without advancing the sequence that generates them. kine uses the id as the
		// revision: a write getting a lower id than the migrated row of the same key would never be visible.
		if _, err := tx.ExecContext(ctx, postgresqlAlignKineSequenceStatement); err != nil {
			return fmt.Errorf("unable to align the kine sequence: %w", err)
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("unable to perform migration transaction: %w", err)
	}

	return nil
}

func NewPostgreSQLConnection(config ConnectionConfig) (Connection, error) {
	opt := &pg.Options{
		Addr:      config.Endpoints[0].String(),
		Database:  config.DBName,
		User:      config.User,
		Password:  config.Password,
		TLSConfig: config.TLSConfig,
	}

	fn := func(dbName string) *pg.DB {
		o := *opt
		o.Database = dbName

		return pg.Connect(&o)
	}

	return &PostgreSQLConnection{
		db:               pg.Connect(opt),
		switchDatabaseFn: fn,
		rootUser:         config.User,
		connection:       config.Endpoints[0],
	}, nil
}

func (r *PostgreSQLConnection) Driver() string {
	return string(kamajiv1alpha1.KinePostgreSQLDriver)
}

func (r *PostgreSQLConnection) UserExists(ctx context.Context, user string) (bool, error) {
	res, err := r.db.ExecContext(ctx, postgresqlUserExists, user)
	if err != nil {
		return false, errors.NewCheckUserExistsError(err)
	}

	return res.RowsReturned() > 0, nil
}

func (r *PostgreSQLConnection) CreateUser(ctx context.Context, user, password string) error {
	_, err := r.db.ExecContext(ctx, postgresqlCreateUserStatement, postgresqlIdent(user), password)
	if err != nil {
		return errors.NewCreateUserError(err)
	}

	return nil
}

func (r *PostgreSQLConnection) UpdateUser(ctx context.Context, user, password string) error {
	_, err := r.db.ExecContext(ctx, postgresqlUpdateUserStatement, postgresqlIdent(user), password)
	if err != nil {
		return errors.NewUpdateUserError(err)
	}

	return nil
}

func (r *PostgreSQLConnection) DBExists(ctx context.Context, dbName string) (bool, error) {
	rows, err := r.db.ExecContext(ctx, postgresqlFetchDBStatement, dbName)
	if err != nil {
		return false, errors.NewCheckDatabaseExistError(err)
	}

	return rows.RowsReturned() > 0, nil
}

func (r *PostgreSQLConnection) CreateDB(ctx context.Context, dbName string) error {
	_, err := r.db.ExecContext(ctx, postgresqlCreateDBStatement, postgresqlIdent(dbName))
	if err != nil {
		return errors.NewCreateDBError(err)
	}

	return nil
}

func (r *PostgreSQLConnection) GrantPrivilegesExists(ctx context.Context, user, dbName string) (bool, error) {
	var hasDatabasePrivilege string

	_, err := r.db.QueryContext(ctx, pg.Scan(&hasDatabasePrivilege), postgresqlShowGrantsStatement, dbName, user)
	if err != nil {
		if strings.Contains(err.Error(), "does not exist") {
			return false, nil
		}

		return false, errors.NewCheckGrantExistsError(err)
	}

	var isOwner string

	if _, err = r.db.QueryContext(ctx, pg.Scan(&isOwner), postgresqlShowOwnershipStatement, dbName, user); err != nil {
		return false, errors.NewCheckGrantExistsError(err)
	}

	var isTableOwner string

	dbConn := r.switchDatabaseFn(dbName)
	defer dbConn.Close()

	tableExists, err := r.kineTableExists(ctx, dbConn)
	if err != nil {
		return false, errors.NewGrantPrivilegesError(err)
	}

	if tableExists {
		if _, err = dbConn.QueryContext(ctx, pg.Scan(&isTableOwner), postgresqlShowTableOwnershipStatement, user, "kine"); err != nil {
			return false, errors.NewCheckGrantExistsError(err)
		}

		return hasDatabasePrivilege == "t" && isOwner == "t" && isTableOwner == "t", nil
	}

	return hasDatabasePrivilege == "t" && isOwner == "t", nil
}

func (r *PostgreSQLConnection) GrantPrivileges(ctx context.Context, user, dbName string) error {
	if _, err := r.db.ExecContext(ctx, postgresqlGrantPrivilegesStatement, postgresqlIdent(dbName), postgresqlIdent(user)); err != nil {
		return errors.NewGrantPrivilegesError(err)
	}

	dbConn := r.switchDatabaseFn(dbName)
	defer dbConn.Close()

	if _, err := dbConn.ExecContext(ctx, postgresqlChangeOwnerStatement, postgresqlIdent(dbName), postgresqlIdent(user)); err != nil {
		return errors.NewGrantPrivilegesError(err)
	}

	tableExists, err := r.kineTableExists(ctx, dbConn)
	if err != nil {
		return errors.NewGrantPrivilegesError(err)
	}

	if tableExists {
		if _, err = dbConn.ExecContext(ctx, postgresqlChangeTableOwnerStatement, postgresqlIdent(user)); err != nil {
			return errors.NewGrantPrivilegesError(err)
		}
	}

	return nil
}

func (r *PostgreSQLConnection) DeleteUser(ctx context.Context, user string) error {
	if _, err := r.db.ExecContext(ctx, postgresqlDropRoleStatement, postgresqlIdent(user)); err != nil {
		return errors.NewDeleteUserError(err)
	}

	return nil
}

func (r *PostgreSQLConnection) DeleteDB(ctx context.Context, dbName string) error {
	if err := r.GrantPrivileges(ctx, r.rootUser, dbName); err != nil {
		return errors.NewCannotDeleteDatabaseError(fmt.Errorf("cannot grant privileges to root user: %w", err))
	}

	if _, err := r.db.ExecContext(ctx, postgresqlDropDBStatement, postgresqlIdent(dbName)); err != nil {
		return errors.NewCannotDeleteDatabaseError(err)
	}

	return nil
}

func (r *PostgreSQLConnection) RevokePrivileges(ctx context.Context, user, dbName string) error {
	if _, err := r.db.ExecContext(ctx, postgresqlRevokePrivilegesStatement, postgresqlIdent(dbName), postgresqlIdent(user)); err != nil {
		return errors.NewRevokePrivilegesError(err)
	}

	return nil
}

func (r *PostgreSQLConnection) GetConnectionString() string {
	return r.connection.String()
}

func (r *PostgreSQLConnection) Close() error {
	if err := r.db.Close(); err != nil {
		return errors.NewCloseConnectionError(err)
	}

	return nil
}

func (r *PostgreSQLConnection) Check(ctx context.Context) error {
	if err := r.db.Ping(ctx); err != nil {
		return errors.NewCheckConnectionError(err)
	}

	return nil
}

func (r *PostgreSQLConnection) kineTableExists(ctx context.Context, db *pg.DB) (bool, error) {
	var tableExists string

	if _, err := db.QueryContext(ctx, pg.Scan(&tableExists), postgresqlKineTableExistsStatement, "public", "kine"); err != nil {
		return false, err
	}

	return tableExists == "t", nil
}

// postgresqlIdent is a PostgreSQL identifier (a database or role name) passed
// to go-pg as a bind parameter. PostgreSQL cannot bind identifiers, so the
// value still ends up inside the statement text, but go-pg appends parameters
// to the already-expanded query instead of scanning them: that keeps a `?` in
// a tenant-controlled name from being treated as a placeholder and swallowing
// the next parameter, such as the role password.
type postgresqlIdent string

// Without this, go-pg would fall back to reflection and render the identifier
// as a string literal.
var _ types.ValueAppender = postgresqlIdent("")

func (i postgresqlIdent) AppendValue(b []byte, _ int) ([]byte, error) {
	return append(b, quotePostgreSQLIdentifier(string(i))...), nil
}

// quotePostgreSQLIdentifier safely quotes a PostgreSQL identifier (such as a
// database or role name) so it can be appended to a statement: it wraps the
// value in double quotes and doubles any embedded double quote, preventing a
// malicious value from breaking out of the identifier and injecting SQL. NUL
// bytes, which are illegal in identifiers, are stripped. The whole value is
// treated as a single identifier (dots are not treated as schema separators),
// preserving the historical behaviour for dotted database/role names; go-pg's
// own pg.Ident is unsuitable for that reason, as it splits on dots and gives
// `*` a special meaning.
func quotePostgreSQLIdentifier(identifier string) string {
	identifier = strings.ReplaceAll(identifier, "\x00", "")

	return `"` + strings.ReplaceAll(identifier, `"`, `""`) + `"`
}
