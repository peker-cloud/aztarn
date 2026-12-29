// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/audit"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/state"
)

// The access benchmark (spec 008 SC-004, FR-025). The decision is measured
// with the whole request of a small answer, over HTTP, with tokens of people
// who have limits: what is reported is more than what the decision adds. The
// audit is one of access_log.max_bytes, the largest that is kept by default.
func init() {
	RegisterSystem(SystemBench{Name: "access", Named: true, Budgets: []string{"access.decision_mean", "access.audit_search"}, Run: runAccess})
}

const (
	accessTenants  = 20
	accessTokens   = 200
	accessRequests = 5000
)

func runAccess(ctx context.Context, _ *SystemEnv) ([]Measurement, error) {
	decision, err := measureDecision(ctx)
	if err != nil {
		return nil, err
	}
	search, err := measureAudit(ctx)
	if err != nil {
		return nil, err
	}
	return []Measurement{{BudgetID: "access.decision_mean", Values: []float64{decision}}, {BudgetID: "access.audit_search", Values: []float64{search}}}, nil
}

// measureDecision returns how long a request takes on average, in
// milliseconds, with as many accounts as there can be.
func measureDecision(ctx context.Context) (mean float64, err error) {
	rt, stop, err := runCollector(true, "", 1)
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, stop()) }()
	by := accounts.By{Actor: state.Actor{User: "bench"}}
	for i := range accessTenants {
		if _, err := rt.Accounts.CreateMapping(by, accounts.MappingValues{
			Provider: "corp", Group: fmt.Sprint(i), Roles: []string{accounts.RoleViewer}, Limits: accounts.Limits{Tenants: []string{fmt.Sprintf("tenant-%02d", i)}},
		}, nil); err != nil {
			return 0, err
		}
	}
	started := time.Now()
	var tokens []string
	for i := range accounts.MaxUsers {
		// People of a provider, since each local one costs a hash of a password.
		signed, err := rt.Accounts.Enter(accounts.Proven{Provider: "corp", Subject: fmt.Sprint(i), Name: fmt.Sprintf("person-%d", i), Groups: []string{fmt.Sprint(i % accessTenants)}},
			state.Actor{}, func(accounts.Change) accounts.Recorder { return nil })
		if err != nil {
			return 0, err
		}
		if i%(accounts.MaxUsers/accessTokens) != 0 {
			continue
		}
		_, secret, err := rt.APITokens.Create(access.NewToken{Name: fmt.Sprintf("bench-%d", i), Owner: signed.User.ID, By: state.Actor{User: "bench"}}, nil)
		if err != nil {
			return 0, err
		}
		tokens = append(tokens, secret)
	}
	fmt.Fprintf(os.Stderr, "bench: access: %d accounts written one by one in %s\n", rt.Accounts.Count(), time.Since(started).Round(time.Second))

	const path = "/saved-searches" // of a person who has none
	open := func(token string) (float64, error) {
		start := time.Now()
		_, err := get(ctx, rt, token, path)
		return float64(time.Since(start).Microseconds()) / 1000, err
	}
	var sum float64
	var took []float64
	for i := range accessRequests + len(tokens) {
		ms, err := open(tokens[i%len(tokens)])
		if err != nil {
			return 0, err
		}
		if i >= len(tokens) { // the first ones open the connection and fill the caches
			took, sum = append(took, ms), sum+ms
		}
	}
	mean = sum / float64(len(took))
	p50, p95, p99 := percentile(took, 50), percentile(took, 95), percentile(took, 99)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+rt.API.Addr().String()+api.Base+path, nil)
	if err != nil {
		return 0, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		return 0, fmt.Errorf("without a token: %s", resp.Status)
	}
	fmt.Fprintf(os.Stderr, "bench: access: %d requests with the tokens of %d people: mean %.2f ms, p50 %.2f, p95 %.2f, p99 %.2f ms with everything that a request does\n",
		len(took), len(tokens), mean, p50, p95, p99)
	return mean, nil
}

// measureAudit fills the largest access record that is kept by default and
// returns how long looking through all of it takes, in milliseconds.
func measureAudit(ctx context.Context) (float64, error) {
	dir, err := os.MkdirTemp("", "aztarn-bench-audit")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(dir)
	d := config.Defaults()
	size := int64(d.AccessLog.MaxBytes)
	end := time.Now().UTC().Truncate(time.Hour)
	const span = 30 * 24 * time.Hour
	clk := clock.NewFake(end.Add(-span))
	l, err := accesslog.Open(accesslog.Options{
		StateDir: dir, Clock: clk, Metrics: metrics.New(), Retention: func() time.Duration { return 2 * span }, MaxBytes: func() int64 { return 2 * size },
	})
	if err != nil {
		return 0, err
	}
	run, stop := context.WithCancel(ctx)
	ended := make(chan struct{})
	go func() { defer close(ended); l.Run(run) }()
	started := time.Now()
	n := 0
	for total := int64(0); total < size; n++ {
		if n%10_000 == 0 {
			if total = audit.Sizes(dir)[audit.Access]; total > 0 { // the rest of the time, for the rest of the size
				at := end.Add(-span).Add(time.Duration(float64(span) * min(float64(total)/float64(size), 1)))
				clk.AdvanceTo(at)
			}
		}
		id := fmt.Sprintf("%016x", n%accounts.MaxUsers)
		who := &access.Identity{Kind: access.KindUser, ID: id, Name: fmt.Sprintf("person-%d", n%accounts.MaxUsers)}
		if err := l.Write(accesslog.Record{
			ID: fmt.Sprintf("%016x", n), Who: accesslog.WhoIs(who), From: fmt.Sprintf("192.0.2.%d", n%250), Client: "Mozilla/5.0 (X11; Linux x86_64) Example/1.0",
			Action: accesslog.CallOpen, Object: &accesslog.Object{Call: fmt.Sprintf("0198c0de-0000-7000-8000-%012x", n)}, Result: accesslog.OK, Calls: new(1),
		}); err != nil {
			stop()
			<-ended
			return 0, err
		}
	}
	stop()
	<-ended
	total := audit.Sizes(dir)[audit.Access]
	fmt.Fprintf(os.Stderr, "bench: access: a record of %d MiB with %d entries, written in %s\n", total>>20, n, time.Since(started).Round(time.Second))
	r := audit.NewReader(dir, clock.Real())
	var slowest float64
	for _, x := range []struct {
		name string
		f    audit.Filter
		all  bool
	}{
		{"the newest 100", audit.Filter{}, false},
		{"the newest 100 of a person", audit.Filter{User: "person-7"}, false},
		{"who opened one call, the first one", audit.Filter{Object: fmt.Sprintf("0198c0de-0000-7000-8000-%012x", 0)}, true},
		{"a call that nobody opened", audit.Filter{Object: "0198c0de-ffff"}, true},
	} {
		x.f.From, x.f.To = end.Add(-2*span), end.Add(time.Hour)
		var took []float64
		found := 0
		for range 6 {
			start := time.Now()
			p, err := r.Read(ctx, "bench", &x.f, "", 100)
			if err != nil {
				return 0, err
			}
			if p.Partial {
				return 0, fmt.Errorf("%s: the search ended before it was complete", x.name)
			}
			took, found = append(took, float64(time.Since(start).Microseconds())/1000), len(p.Entries)
		}
		fmt.Fprintf(os.Stderr, "bench: access:   %-36s p50 %8.1f ms, at most %8.1f ms, %d records\n", x.name, median(took), percentile(took, 100), found)
		if want := map[bool]int{false: 100, true: 1}[x.all]; found != want && x.f.Object != "0198c0de-ffff" {
			return 0, fmt.Errorf("%s: %d records", x.name, found)
		}
		slowest = max(slowest, percentile(took, 100))
	}
	return slowest, nil
}
