// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pg

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Roles is a new database with the three roles of spec 003 R-07: the
// maintenance role owns the database, the others have no rights yet.
type Roles struct {
	Admin, Maintenance, Writer, Reader string // DSNs
	WriterRole, ReaderRole             string // names
}

// NewRoles creates a database and its roles; both are dropped when the
// test ends.
func NewRoles(t testing.TB) Roles {
	t.Helper()
	needServer(t)
	r, drop, err := CreateRoles(srv.admin)
	if err != nil {
		t.Fatalf("pg: %v", err)
	}
	t.Cleanup(drop)
	return r
}

// CreateRoles creates a database with its roles on the server of admin.
func CreateRoles(admin string) (r Roles, drop func(), err error) {
	var b [6]byte
	_, _ = rand.Read(b[:])
	suffix := hex.EncodeToString(b[:])
	password := "pw-" + rand.Text() // not part of a name, so tests can look for it
	db, maint, writer, reader := "aztarn_test_"+suffix, "aztarn_maint_"+suffix, "aztarn_writer_"+suffix, "aztarn_reader_"+suffix
	exec := func(sql ...string) error {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		c, err := pgx.Connect(ctx, admin)
		if err != nil {
			return err
		}
		defer c.Close(ctx)
		for _, s := range sql {
			if _, err := c.Exec(ctx, s); err != nil {
				return err
			}
		}
		return nil
	}
	// The roles own objects in the database, so it goes first.
	drop = func() {
		_ = exec("DROP DATABASE IF EXISTS "+db+" WITH (FORCE)", fmt.Sprintf("DROP ROLE IF EXISTS %s, %s, %s", maint, writer, reader))
	}
	var sql []string
	for _, name := range []string{maint, writer, reader} {
		sql = append(sql, fmt.Sprintf("CREATE ROLE %s LOGIN PASSWORD '%s'", name, password))
	}
	if err := exec(append(sql, "CREATE DATABASE "+db+" OWNER "+maint)...); err != nil {
		drop()
		return Roles{}, nil, err
	}
	dsn := withDatabase(admin, db)
	return Roles{
		Admin: dsn, Maintenance: withUser(dsn, maint, password), Writer: withUser(dsn, writer, password), Reader: withUser(dsn, reader, password),
		WriterRole: writer, ReaderRole: reader,
	}, drop, nil
}

// withUser replaces the user of a URL or keyword/value DSN.
func withUser(dsn, user, password string) string {
	if u, err := url.Parse(dsn); err == nil && (u.Scheme == "postgres" || u.Scheme == "postgresql") {
		u.User = url.UserPassword(user, password)
		return u.String()
	}
	var kept []string
	for _, f := range strings.Fields(dsn) {
		if !strings.HasPrefix(f, "user=") && !strings.HasPrefix(f, "password=") {
			kept = append(kept, f)
		}
	}
	return strings.Join(append(kept, "user="+user, "password="+password), " ")
}
