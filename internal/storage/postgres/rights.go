// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package postgres

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Table classes: the comment of a table starts with one of them.
const (
	classCallData    = "call data"
	classOperational = "operational"
	classAppendOnly  = "append-only"
)

// classRights are the rights of the writer and the reader on the tables of
// each class. Maintenance owns every table.
var classRights = map[string]map[Role][]string{
	classCallData:    {RoleWriter: {"INSERT"}, RoleReader: {"SELECT"}},
	classOperational: {RoleWriter: {"SELECT"}, RoleReader: {"SELECT"}},
	classAppendOnly:  {RoleWriter: {"INSERT"}, RoleReader: {"SELECT"}},
}

// writerColumns are the columns the writer may update: the range of start
// times of a day. It cannot change the state of a day, because maintenance
// drops days by their state.
var writerColumns = map[string][]string{"ops.storage_day": {"min_start", "max_start"}}

// tableRights are the rights that are tested on every table.
var tableRights = []string{"SELECT", "INSERT", "UPDATE", "DELETE", "TRUNCATE"}

type tableInfo struct {
	name  string // schema.table
	class string
}

// parentTables lists the tables of both schemas without the partitions of
// single days.
func parentTables(ctx context.Context, q querier) ([]tableInfo, error) {
	rows, err := q.Query(ctx, "SELECT n.nspname || '.' || c.relname, split_part(coalesce(obj_description(c.oid, 'pg_class'), ''), ':', 1)"+
		" FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace"+
		" WHERE n.nspname IN ('calls', 'ops') AND c.relkind IN ('r', 'p') AND NOT c.relispartition ORDER BY 1")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (t tableInfo, err error) {
		err = r.Scan(&t.name, &t.class)
		return t, err
	})
}

// grant gives the roles exactly the rights of each table's class.
func grant(ctx context.Context, tx pgx.Tx, writer, reader string) error {
	roles := map[Role]string{RoleWriter: writer, RoleReader: reader}
	for _, r := range []Role{RoleWriter, RoleReader} {
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_roles WHERE rolname = $1)", roles[r]).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return errcode.New(errcode.StorageRoleRights, roles[r], "it does not exist")
		}
	}
	tables, err := parentTables(ctx, tx)
	if err != nil {
		return err
	}
	w, r := pgx.Identifier{writer}.Sanitize(), pgx.Identifier{reader}.Sanitize()
	sql := []string{fmt.Sprintf("GRANT USAGE ON SCHEMA calls, ops TO %s, %s", w, r)}
	for _, t := range tables {
		rights, ok := classRights[t.class]
		if !ok {
			return fmt.Errorf("table %s has no class in its comment", t.name)
		}
		sql = append(
			sql,
			fmt.Sprintf("REVOKE ALL ON %s FROM PUBLIC, %s, %s", t.name, w, r),
			fmt.Sprintf("GRANT %s ON %s TO %s", strings.Join(rights[RoleWriter], ", "), t.name, w),
			fmt.Sprintf("GRANT %s ON %s TO %s", strings.Join(rights[RoleReader], ", "), t.name, r),
		)
		if c := writerColumns[t.name]; c != nil {
			sql = append(sql, fmt.Sprintf("GRANT UPDATE (%s) ON %s TO %s", strings.Join(c, ", "), t.name, w))
		}
	}
	_, err = tx.Exec(ctx, strings.Join(sql, ";\n"))
	return err
}

// roleProblems compares the rights of the connected role with those of
// role and returns the differences, in the order of the catalog.
func roleProblems(ctx context.Context, q querier, role Role) (name string, diffs []string, err error) {
	var super bool
	if err := q.QueryRow(ctx, "SELECT current_user::text, rolsuper FROM pg_roles WHERE rolname = current_user").Scan(&name, &super); err != nil {
		return "", nil, err
	}
	if role == RoleMaintenance {
		rows, err := q.Query(ctx, "SELECT nspname::text FROM pg_namespace WHERE nspname IN ('calls', 'ops') AND NOT pg_has_role(nspowner, 'USAGE') ORDER BY 1")
		if err != nil {
			return "", nil, err
		}
		schemas, err := pgx.CollectRows(rows, pgx.RowTo[string])
		for _, s := range schemas {
			diffs = append(diffs, "does not own schema "+s)
		}
		return name, diffs, err
	}
	if super {
		return name, []string{"it is a superuser"}, nil
	}
	rows, err := q.Query(ctx, "SELECT nspname::text, has_schema_privilege(oid, 'USAGE'), has_schema_privilege(oid, 'CREATE') FROM pg_namespace WHERE nspname IN ('calls', 'ops') ORDER BY 1")
	if err != nil {
		return "", nil, err
	}
	var schema string
	var usage, create bool
	if _, err := pgx.ForEachRow(rows, []any{&schema, &usage, &create}, func() error {
		if !usage {
			diffs = append(diffs, "cannot use schema "+schema)
		}
		if create {
			diffs = append(diffs, "can create tables in schema "+schema)
		}
		return nil
	}); err != nil {
		return "", nil, err
	}

	tables, err := parentTables(ctx, q)
	if err != nil {
		return "", nil, err
	}
	class := map[string]string{}
	for _, t := range tables {
		class[t.name] = t.class
	}
	// Rights on the parents, then on every column that can be updated.
	rows, err = q.Query(ctx, "SELECT n.nspname || '.' || c.relname, p, has_table_privilege(c.oid, p)"+
		" FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace CROSS JOIN unnest($1::text[]) WITH ORDINALITY AS t(p, i)"+
		" WHERE n.nspname IN ('calls', 'ops') AND c.relkind IN ('r', 'p') AND NOT c.relispartition ORDER BY 1, i", tableRights)
	if err != nil {
		return "", nil, err
	}
	var table, right string
	var has bool
	if _, err := pgx.ForEachRow(rows, []any{&table, &right, &has}, func() error {
		switch want := slices.Contains(classRights[class[table]][role], right); {
		case want && !has:
			diffs = append(diffs, "cannot "+right+" on "+table)
		case !want && has:
			diffs = append(diffs, "can "+right+" on "+table)
		}
		return nil
	}); err != nil {
		return "", nil, err
	}
	rows, err = q.Query(ctx, "SELECT n.nspname || '.' || c.relname, a.attname::text, has_column_privilege(c.oid, a.attnum, 'UPDATE') AND NOT has_table_privilege(c.oid, 'UPDATE'),"+
		" has_column_privilege(c.oid, a.attnum, 'UPDATE')"+
		" FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace JOIN pg_attribute a ON a.attrelid = c.oid"+
		" WHERE n.nspname IN ('calls', 'ops') AND c.relkind IN ('r', 'p') AND NOT c.relispartition AND a.attnum > 0 AND NOT a.attisdropped ORDER BY 1, a.attnum")
	if err != nil {
		return "", nil, err
	}
	var column string
	var only bool
	if _, err := pgx.ForEachRow(rows, []any{&table, &column, &only, &has}, func() error {
		want := role == RoleWriter && slices.Contains(writerColumns[table], column)
		switch {
		case want && !has:
			diffs = append(diffs, "cannot UPDATE "+table+"."+column)
		case !want && only:
			diffs = append(diffs, "can UPDATE "+table+"."+column)
		}
		return nil
	}); err != nil {
		return "", nil, err
	}
	// Days are read and written through their parent only.
	var days int
	err = q.QueryRow(ctx, "SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace"+
		" WHERE n.nspname = 'calls' AND c.relispartition AND c.relkind = 'r' AND has_table_privilege(c.oid, 'SELECT, INSERT, UPDATE, DELETE, TRUNCATE')").Scan(&days)
	if days > 0 {
		diffs = append(diffs, fmt.Sprintf("has rights on %d tables of single days", days))
	}
	return name, diffs, err
}

// maxDiffs is how many differences the message of AZ-1205 lists.
const maxDiffs = 5

// checkRole returns AZ-1205 when the connected role has not exactly the
// rights of role.
func checkRole(ctx context.Context, q querier, role Role) error {
	name, diffs, err := roleProblems(ctx, q, role)
	if err != nil {
		return classify(err)
	}
	if len(diffs) == 0 {
		return nil
	}
	return rightsError(name, diffs)
}

func rightsError(name string, diffs []string) error {
	list := diffs
	if len(list) > maxDiffs {
		list = append(slices.Clone(list[:maxDiffs]), fmt.Sprintf("and %d more", len(diffs)-maxDiffs))
	}
	return errcode.New(errcode.StorageRoleRights, name, strings.Join(list, ", "))
}
