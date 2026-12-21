// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package datastore

import (
	"strings"
	"testing"

	"github.com/go-pg/pg/v10/orm"
)

// formatPostgreSQLQuery renders a statement the way *pg.DB does before sending
// it on the wire: pg.Connect hands every Exec/Query to an orm.Formatter, which
// expands the `?` placeholders against the supplied parameters.
func formatPostgreSQLQuery(statement string, params ...interface{}) string {
	return string(orm.NewFormatter().FormatQuery(nil, statement, params...))
}

// TestQuotePostgreSQLIdentifierNeutralisesInjection ensures a malicious
// identifier cannot break out of the double-quote quoting and stack additional
// statements, which is the regression behind the dataStoreSchema/
// dataStoreUsername SQL injection.
func TestQuotePostgreSQLIdentifierNeutralisesInjection(t *testing.T) {
	// A tenant-controlled value attempting to stack a DROP DATABASE statement by
	// closing the identifier with a double quote (PostgreSQL executes stacked
	// statements over the simple query protocol used for these DDL calls).
	payload := `x"; DROP DATABASE victim; -- `

	// Every embedded double quote is doubled, so the whole payload stays a single
	// quoted identifier instead of terminating it early.
	want := `"x""; DROP DATABASE victim; -- "`
	if got := quotePostgreSQLIdentifier(payload); got != want {
		t.Fatalf("quotePostgreSQLIdentifier(%q) = %q, want %q", payload, got, want)
	}

	// Structural safety property: stripping the outer quotes and collapsing the
	// doubled quotes must leave no lone double quote that could close the
	// identifier prematurely.
	inner := want[1 : len(want)-1]
	if strings.Contains(strings.ReplaceAll(inner, `""`, ""), `"`) {
		t.Fatalf("a lone double quote survived quoting: %q", want)
	}
}

// TestQuotePostgreSQLIdentifierPreservesDottedNames guards the defaulter, which
// can produce dotted database/role names from a TenantControlPlane whose name
// contains a dot: the value must remain a single identifier.
func TestQuotePostgreSQLIdentifierPreservesDottedNames(t *testing.T) {
	if got, want := quotePostgreSQLIdentifier("ns_foo.bar"), `"ns_foo.bar"`; got != want {
		t.Fatalf("dotted identifier altered: got %q want %q", got, want)
	}

	// Confirm it renders as a single identifier in a CREATE DATABASE, rather
	// than being split into a schema-qualified "ns_foo"."bar" the way go-pg's
	// own pg.Ident would.
	if got, want := formatPostgreSQLQuery(postgresqlCreateDBStatement, postgresqlIdent("ns_foo.bar")), `CREATE DATABASE "ns_foo.bar"`; got != want {
		t.Fatalf("statement = %q, want %q", got, want)
	}
}

// TestPostgreSQLRoleNameCannotConsumePlaceholders covers the role-name `?`
// injection. Quoting the identifier into the statement before go-pg expanded
// the placeholders meant a trailing `?` (or numbered `?0`) in a
// TenantControlPlane-controlled role name was read as a placeholder: the
// password literal was substituted inside the identifier, and a double quote in
// that password (which PostgreSQL string escaping leaves untouched) closed the
// identifier and stacked a statement running as the DataStore administrator.
// The old rendering was
//
//	CREATE ROLE "kamaji'x"; CREATE ROLE attacker SUPERUSER; --'" LOGIN PASSWORD ?
func TestPostgreSQLRoleNameCannotConsumePlaceholders(t *testing.T) {
	// Both halves are reachable from one namespace: the role name comes from
	// the TenantControlPlane spec, the password from the DataStore config Secret.
	password := `x"; CREATE ROLE attacker SUPERUSER; --`

	for _, role := range []string{`kamaji?`, `kamaji?0`} {
		t.Run(role, func(t *testing.T) {
			for statement, want := range map[string]string{
				postgresqlCreateUserStatement: `CREATE ROLE "` + role + `" LOGIN PASSWORD 'x"; CREATE ROLE attacker SUPERUSER; --'`,
				postgresqlUpdateUserStatement: `ALTER ROLE "` + role + `" WITH PASSWORD 'x"; CREATE ROLE attacker SUPERUSER; --'`,
			} {
				if got := formatPostgreSQLQuery(statement, postgresqlIdent(role), password); got != want {
					t.Errorf("statement %q rendered as %q, want %q", statement, got, want)
				}
			}
		})
	}
}

// TestPostgreSQLStatementsRenderHostileIdentifiers pins the rendering of every
// statement that carries an identifier, with names chosen to trip the two ways
// a placeholder can misfire: a trailing `?` (read as a positional placeholder)
// and an embedded double quote (which has to be doubled). Exact matches also
// catch a future statement that spells a placeholder as `?user`, which go-pg
// would treat as a named parameter and leave in the query verbatim.
func TestPostgreSQLStatementsRenderHostileIdentifiers(t *testing.T) {
	const (
		db       = `db?`
		user     = `ev?l"x`
		password = `p'w"`
	)

	for name, tc := range map[string]struct {
		statement string
		params    []interface{}
		want      string
	}{
		"createDB": {
			postgresqlCreateDBStatement,
			[]interface{}{postgresqlIdent(db)},
			`CREATE DATABASE "db?"`,
		},
		"createUser": {
			postgresqlCreateUserStatement,
			[]interface{}{postgresqlIdent(user), password},
			`CREATE ROLE "ev?l""x" LOGIN PASSWORD 'p''w"'`,
		},
		"updateUser": {
			postgresqlUpdateUserStatement,
			[]interface{}{postgresqlIdent(user), password},
			`ALTER ROLE "ev?l""x" WITH PASSWORD 'p''w"'`,
		},
		"grantPrivileges": {
			postgresqlGrantPrivilegesStatement,
			[]interface{}{postgresqlIdent(db), postgresqlIdent(user)},
			`GRANT CONNECT, CREATE ON DATABASE "db?" TO "ev?l""x"`,
		},
		"changeOwner": {
			postgresqlChangeOwnerStatement,
			[]interface{}{postgresqlIdent(db), postgresqlIdent(user)},
			`ALTER DATABASE "db?" OWNER TO "ev?l""x"`,
		},
		"changeTableOwner": {
			postgresqlChangeTableOwnerStatement,
			[]interface{}{postgresqlIdent(user)},
			`ALTER TABLE kine OWNER TO "ev?l""x"`,
		},
		"revokePrivileges": {
			postgresqlRevokePrivilegesStatement,
			[]interface{}{postgresqlIdent(db), postgresqlIdent(user)},
			`REVOKE ALL PRIVILEGES ON DATABASE "db?" FROM "ev?l""x"`,
		},
		"dropRole": {
			postgresqlDropRoleStatement,
			[]interface{}{postgresqlIdent(user)},
			`DROP ROLE "ev?l""x"`,
		},
		"dropDB": {
			postgresqlDropDBStatement,
			[]interface{}{postgresqlIdent(db)},
			`DROP DATABASE "db?" WITH (FORCE)`,
		},
	} {
		if got := formatPostgreSQLQuery(tc.statement, tc.params...); got != tc.want {
			t.Errorf("%s rendered as %q, want %q", name, got, tc.want)
		}
	}
}

// TestPostgreSQLStatementsAreConstant is the structural guard behind the fix:
// no caller-controlled text may reach the string go-pg scans for placeholders,
// so every statement has to be a constant with `?` for each injected value.
func TestPostgreSQLStatementsAreConstant(t *testing.T) {
	for name, statement := range map[string]string{
		"createDB":         postgresqlCreateDBStatement,
		"createUser":       postgresqlCreateUserStatement,
		"updateUser":       postgresqlUpdateUserStatement,
		"grantPrivileges":  postgresqlGrantPrivilegesStatement,
		"changeOwner":      postgresqlChangeOwnerStatement,
		"changeTableOwner": postgresqlChangeTableOwnerStatement,
		"revokePrivileges": postgresqlRevokePrivilegesStatement,
		"dropRole":         postgresqlDropRoleStatement,
		"dropDB":           postgresqlDropDBStatement,
		"fetchDB":          postgresqlFetchDBStatement,
		"userExists":       postgresqlUserExists,
		"showGrants":       postgresqlShowGrantsStatement,
		"showOwnership":    postgresqlShowOwnershipStatement,
		"showTableOwner":   postgresqlShowTableOwnershipStatement,
		"kineTableExists":  postgresqlKineTableExistsStatement,
	} {
		if strings.Contains(statement, "%") {
			t.Errorf("%s statement still has a formatting verb, values must be passed as parameters: %q", name, statement)
		}
	}
}

func TestQuotePostgreSQLIdentifierStripsNUL(t *testing.T) {
	if got := quotePostgreSQLIdentifier("a\x00b"); strings.ContainsRune(got, 0) {
		t.Fatalf("NUL byte survived quoting: %q", got)
	}
}
