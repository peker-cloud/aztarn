// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/postgres"
)

const (
	outageRate = 50 // calls that close per second
	outageLead = 10 * time.Second
	outageTime = 5 * time.Minute
	outageMax  = 5 * time.Minute // for the queue to become empty again
)

// gate is a network path to the database that can be closed.
type gate struct {
	ln            net.Listener
	network, addr string

	mu     sync.Mutex
	closed bool
	conns  map[net.Conn]bool
}

func newGate(dsn string) (*gate, string, error) {
	c, err := pgconn.ParseConfig(dsn)
	if err != nil {
		return nil, "", err
	}
	g := &gate{conns: map[net.Conn]bool{}}
	g.network, g.addr = pgconn.NetworkAddress(c.Host, c.Port)
	if g.ln, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		return nil, "", err
	}
	go func() {
		for {
			in, err := g.ln.Accept()
			if err != nil {
				return
			}
			go g.serve(in)
		}
	}()
	u := url.URL{Scheme: "postgres", User: url.UserPassword(c.User, c.Password), Host: g.ln.Addr().String(), Path: "/" + c.Database, RawQuery: "sslmode=disable"}
	return g, u.String(), nil
}

func (g *gate) serve(in net.Conn) {
	defer in.Close()
	out, err := net.Dial(g.network, g.addr)
	if err != nil {
		return
	}
	defer out.Close()
	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return
	}
	g.conns[in], g.conns[out] = true, true
	g.mu.Unlock()
	go func() { _, _ = io.Copy(out, in); _ = out.Close() }()
	_, _ = io.Copy(in, out)
	g.mu.Lock()
	delete(g.conns, in)
	delete(g.conns, out)
	g.mu.Unlock()
}

// set cuts every connection and refuses new ones, or allows them again.
func (g *gate) set(closed bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.closed = closed
	if closed {
		for c := range g.conns {
			_ = c.Close()
		}
	}
}

// outageDuration is AZTARN_BENCH_OUTAGE_S or the five minutes of SC-008.
func outageDuration() (time.Duration, error) {
	v := os.Getenv("AZTARN_BENCH_OUTAGE_S")
	if v == "" {
		return outageTime, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("AZTARN_BENCH_OUTAGE_S=%q is not a number of seconds", v)
	}
	return time.Duration(n) * time.Second, nil
}

// runStorageOutage closes calls at a constant rate into the write queue of
// the default configuration, takes the database away, and compares what is
// stored in the end with what was closed (SC-008).
func runStorageOutage(ctx context.Context, _ *SystemEnv) ([]Measurement, error) {
	length, err := outageDuration()
	if err != nil {
		return nil, err
	}
	templates, err := typicalCalls()
	if err != nil {
		return nil, err
	}
	db, err := startBenchDB()
	if err != nil {
		return nil, err
	}
	defer db.stop()
	g, dsn, err := newGate(db.Writer)
	if err != nil {
		return nil, err
	}
	defer g.ln.Close()
	o := db.options()
	direct := o.DSN
	o.DSN = func(r postgres.Role) (string, error) {
		if r == postgres.RoleWriter {
			return dsn, nil
		}
		return direct(r)
	}
	today := storage.DateOf(time.Now())
	s, err := postgres.Open(ctx, o, postgres.StartOptions{Maintain: true, Days: []storage.Date{today, today.Add(1)}})
	if err != nil {
		return nil, err
	}
	defer s.Close()
	cfg, reg := config.Defaults(), metrics.New()
	q := writeq.New(s, writeq.Options{MaxBytes: int64(cfg.WriteQ.MaxBytes), Batch: cfg.WriteQ.Batch, Clock: clock.Real(), Metrics: reg})
	qctx, stop := context.WithCancel(ctx)
	defer stop()
	go q.Run(qctx)

	closed := map[writeq.UUID]bool{}
	fill := 0.0
	send := func(d time.Duration) error {
		t := time.NewTicker(time.Second / outageRate)
		defer t.Stop()
		for range int(d.Seconds() * outageRate) {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-t.C:
			}
			r := copyOf(templates[len(closed)%len(templates)], time.Now())
			closed[r.UUID] = true
			q.Push(r)
			fill = max(fill, q.Fill())
		}
		return nil
	}
	if err := send(outageLead); err != nil {
		return nil, err
	}
	g.set(true)
	if err := send(length); err != nil {
		return nil, err
	}
	if !q.Failing() {
		return nil, errors.New("the database was not away")
	}
	g.set(false)
	back := time.Now()
	if err := send(outageLead); err != nil {
		return nil, err
	}
	for q.Len() > 0 {
		if time.Since(back) > outageMax {
			return nil, fmt.Errorf("%d calls still wait %s after the outage", q.Len(), outageMax)
		}
		time.Sleep(100 * time.Millisecond)
	}
	caught := time.Since(back)

	missing, rows := len(closed), 0
	if err := db.admin(ctx, func(c *pgx.Conn) error {
		r, err := c.Query(ctx, "SELECT call_uuid FROM calls.call")
		if err != nil {
			return err
		}
		var id [16]byte
		_, err = pgx.ForEachRow(r, []any{&id}, func() error {
			rows++
			if closed[writeq.UUID(id)] {
				delete(closed, writeq.UUID(id))
				missing--
			}
			return nil
		})
		return err
	}); err != nil {
		return nil, err
	}
	total := missing + rows
	repeated := 0
	if err := db.admin(ctx, func(c *pgx.Conn) error {
		return c.QueryRow(ctx, "SELECT count(*) - count(DISTINCT call_uuid) FROM calls.call").Scan(&repeated)
	}); err != nil {
		return nil, err
	}
	fmt.Fprintf(os.Stderr, "bench: storage-outage: %d calls at %d per second, %s without the database; queue at most %.0f %% full and empty %s after it; %d missing, %d repeated, %d dropped by the queue\n",
		total-repeated, outageRate, length, 100*fill, caught.Round(time.Second), missing, repeated, reg.Counter("collector_drops_total", writeq.ReasonQueueFull).Value())
	return []Measurement{{BudgetID: "storage.missing_calls", Values: []float64{float64(missing)}}, {BudgetID: "storage.repeated_calls", Values: []float64{float64(repeated)}}}, nil
}
