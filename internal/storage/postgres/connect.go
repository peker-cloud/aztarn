// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package postgres

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgconn/ctxwatch"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Role is one of the three database roles (R-07).
type Role string

// Roles.
const (
	RoleWriter      Role = "writer"
	RoleReader      Role = "reader"
	RoleMaintenance Role = "maintenance"
)

// Options configure the backend.
type Options struct {
	// DSN returns the connection string of a role. It is called for every
	// new connection, so a changed credential file is used at once. Its
	// errors must not contain the string.
	DSN              func(Role) (string, error)
	AllowInsecureTLS bool
	// WriterRole and ReaderRole receive the rights of migrations.
	WriterRole, ReaderRole string
	ReaderConnections      int
	ReadTimeout            func() time.Duration
	AsyncCommit            func() bool
	// Paused reports that the disk limit is reached: Write then stores
	// nothing and returns storage.ErrPaused.
	Paused  func() bool
	Clock   clock.Clock
	Metrics *metrics.Registry

	// dial replaces the network connection in tests.
	dial func(ctx context.Context, network, addr string) (net.Conn, error)
}

// FromConfig returns the options of a configuration. cfg returns the
// configuration in effect; env reads the credentials.
func FromConfig(cfg func() *config.Config, env config.Env, clk clock.Clock, reg *metrics.Registry) Options {
	p := cfg().Storage.Postgres
	return Options{
		DSN: func(r Role) (string, error) {
			switch r {
			case RoleWriter:
				return config.ReadSecret(env, p.Writer.DSNEnv, p.Writer.DSNFile)
			case RoleReader:
				return config.ReadSecret(env, p.Reader.DSNEnv, p.Reader.DSNFile)
			}
			if p.Maintenance.DSNEnv == "" && p.Maintenance.DSNFile == "" {
				return "", errors.New("no maintenance credential is configured")
			}
			return config.ReadSecret(env, p.Maintenance.DSNEnv, p.Maintenance.DSNFile)
		},
		AllowInsecureTLS: p.AllowInsecureTLS, WriterRole: p.Roles.Writer, ReaderRole: p.Roles.Reader,
		ReaderConnections: p.ReaderConnections,
		ReadTimeout:       func() time.Duration { return cfg().Storage.ReadTimeout.D() },
		AsyncCommit:       func() bool { return cfg().Storage.Postgres.AsyncCommit },
		Clock:             clk, Metrics: reg,
	}
}

func (o Options) withDefaults() Options {
	if o.ReaderConnections <= 0 {
		o.ReaderConnections = 4
	}
	if o.ReadTimeout == nil {
		o.ReadTimeout = func() time.Duration { return 5 * time.Second }
	}
	if o.AsyncCommit == nil {
		o.AsyncCommit = func() bool { return true }
	}
	if o.Paused == nil {
		o.Paused = func() bool { return false }
	}
	if o.Clock == nil {
		o.Clock = clock.Real()
	}
	if o.Metrics == nil {
		o.Metrics = metrics.New()
	}
	return o
}

// connectTimeout applies when the connection string has no connect_timeout.
const connectTimeout = 10 * time.Second

// connect opens a connection of a role. The error wraps
// storage.ErrUnavailable and never contains a credential.
func (o Options) connect(ctx context.Context, r Role) (*pgx.Conn, error) {
	unavailable := func(err error) error {
		return fmt.Errorf("%w: %s connection: %w", storage.ErrUnavailable, r, err)
	}
	dsn, err := o.DSN(r)
	if err != nil {
		return nil, unavailable(err)
	}
	if err := config.CheckDSN(dsn, o.AllowInsecureTLS); err != nil {
		return nil, unavailable(err)
	}
	c, err := pgx.ParseConfig(dsn)
	if err != nil { // checked above; pgx may refuse options of its own
		return nil, unavailable(errors.New("not a valid PostgreSQL connection string"))
	}
	if c.ConnectTimeout == 0 {
		c.ConnectTimeout = connectTimeout
	}
	if o.dial != nil {
		c.DialFunc = o.dial
	}
	if r == RoleReader {
		// A reader who leaves ends the statement in the server too.
		c.BuildContextWatcherHandler = func(pc *pgconn.PgConn) ctxwatch.Handler {
			return &pgconn.CancelRequestContextWatcherHandler{Conn: pc, DeadlineDelay: readGrace}
		}
	}
	c.RuntimeParams["application_name"] = "aztarn " + string(r)
	c.RuntimeParams["timezone"] = "UTC"
	c.RuntimeParams["search_path"] = "pg_catalog"
	conn, err := pgx.ConnectConfig(ctx, c)
	if err != nil {
		return nil, unavailable(errors.New(connectReason(err)))
	}
	return conn, nil
}

// connectReason is the text of a connection failure. pgx names the host,
// the user and the database, never the password.
func connectReason(err error) string {
	return strings.Join(strings.Fields(err.Error()), " ")
}

func closeConn(c *pgx.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = c.Close(ctx)
}

// Advisory locks: the first key is common to Aztarn ("aztr").
const (
	lockClass    = 0x617a7472
	lockWriter   = 1 // held by the session of the writer
	lockMigrate  = 2 // held by each transaction that changes the schema or prepares days
	lockMaintain = 3 // held by the session of a maintenance run
)

// PostgreSQL error codes this package reacts to.
const (
	codeUniqueViolation = "23505"
	codeQueryCanceled   = "57014"
	codeNoPrivilege     = "42501"
	codeLockTimeout     = "55P03"
)

// sqlState returns the PostgreSQL error code of err, or "".
func sqlState(err error) string {
	if pe, ok := errors.AsType[*pgconn.PgError](err); ok {
		return pe.Code
	}
	return ""
}

// classify maps an error to those of the storage interface: a server that
// goes away, refuses connections or shuts down is unavailable.
func classify(err error) error {
	if err == nil || errors.Is(err, storage.ErrUnavailable) || errors.Is(err, storage.ErrDayDropped) {
		return err
	}
	code := sqlState(err)
	switch {
	case code == codeQueryCanceled:
		return fmt.Errorf("%w: %w", storage.ErrTimeout, err)
	case code == "" || strings.HasPrefix(code, "08") || strings.HasPrefix(code, "57P") || strings.HasPrefix(code, "53"):
		if errors.Is(err, context.Canceled) {
			return err
		}
		return fmt.Errorf("%w: %w", storage.ErrUnavailable, err)
	}
	return err
}

// startError gives a start failure its code: AZ-1201 unless it has one.
func startError(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[*errcode.Error](err); ok {
		return err
	}
	return errcode.New(errcode.StorageUnreachable, err.Error())
}
