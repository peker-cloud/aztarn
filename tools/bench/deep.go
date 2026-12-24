// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/collector"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/sqlite"
)

// The benchmark of deep searches (spec 004 SC-003). Searches with an index
// run one after the other in turns without and with a deep search, so that
// what changes slowly in the host counts for both, and calls arrive all the
// time.
func init() {
	RegisterSystem(SystemBench{Name: "deep-search", Named: true, Budgets: []string{"deep.share", "deep.search_p95", "deep.drops"}, Run: runDeep})
}

const (
	deepTurn   = 20 * time.Second // more than two windows of the share
	deepSettle = 2 * time.Second
	deepQueued = 4 // deep searches for each turn
	// deepSQLiteCalls bounds the day in SQLite, which is for small
	// installations.
	deepSQLiteCalls = 100_000
)

// deepResult is what was measured with one engine.
type deepResult struct{ share, increase, drops float64 }

func runDeep(ctx context.Context, env *SystemEnv) ([]Measurement, error) {
	if env.Profile.Rates.CollectorNewCPS < 1 || env.Profile.Rates.DurationS < 1 {
		return nil, errors.New("the profile has no rates")
	}
	engines := []func(context.Context, *SystemEnv) (*deepResult, error){deepPostgres, deepSQLite}
	switch s := os.Getenv("BENCH_SINK"); s {
	case "":
	case "postgres":
		engines = engines[:1]
	case "sqlite":
		engines = engines[1:]
	default:
		return nil, fmt.Errorf("BENCH_SINK=%q is not postgres or sqlite", s)
	}
	var share, increase, drops []float64
	for _, run := range engines {
		r, err := run(ctx, env)
		if err != nil {
			return nil, err
		}
		share, increase, drops = append(share, r.share), append(increase, r.increase), append(drops, r.drops)
	}
	return []Measurement{{BudgetID: "deep.share", Values: share}, {BudgetID: "deep.search_p95", Values: increase}, {BudgetID: "deep.drops", Values: drops}}, nil
}

func deepPostgres(ctx context.Context, env *SystemEnv) (_ *deepResult, err error) {
	d, err := fillOpenData(ctx, env)
	if err != nil {
		return nil, err
	}
	defer d.close()
	d.s.Close()
	rt, stop, err := apiCollector(d.db, env.Profile.Dataset.Days)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, stop()) }()
	return measureDeep(ctx, env, rt, "PostgreSQL, "+d.about)
}

func deepSQLite(ctx context.Context, env *SystemEnv) (_ *deepResult, err error) {
	calls, err := callsPerDay(env.Profile.Dataset.CallsTargetDay)
	if err != nil {
		return nil, err
	}
	calls = min(calls, deepSQLiteCalls)
	templates, err := typicalCalls()
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "aztarn-bench-deep")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	data := filepath.Join(dir, "data")
	day := storage.DateOf(time.Now()).Add(-1)
	s, err := sqlite.Open(ctx, sqlite.Options{Dir: data, Metrics: metrics.New()}, sqlite.StartOptions{Days: []storage.Date{day, day.Add(1)}})
	if err != nil {
		return nil, err
	}
	_, err = fill(ctx, s, templates, day, calls, calls)
	if err = errors.Join(err, s.Close()); err != nil {
		return nil, err
	}
	rt, stop, err := runCollector(true, fmt.Sprintf("  backend: sqlite\n  sqlite: {dir: '%s'}\n", filepath.ToSlash(data)), 1)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, stop()) }()
	return measureDeep(ctx, env, rt, fmt.Sprintf("SQLite, %d calls in a day", calls))
}

func measureDeep(ctx context.Context, env *SystemEnv, rt *collector.Runtime, about string) (*deepResult, error) {
	_, token, err := rt.APITokens.Create(access.NewToken{
		Name: "bench", Permissions: []access.Permission{access.ViewCalls, access.ViewRaw, access.DeepSearch}, By: state.Actor{User: "bench"},
	}, nil)
	if err != nil {
		return nil, err
	}
	day := storage.DateOf(time.Now()).Add(-1)
	span := url.Values{"from": {day.String()}, "to": {day.Add(1).String()}}
	var found api.Calls
	b, err := get(ctx, rt, token, "/calls?limit=500&"+span.Encode())
	if err == nil {
		err = json.Unmarshal(b, &found)
	}
	if err != nil || len(found.Calls) < 100 {
		return nil, fmt.Errorf("%d calls to search for: %w", len(found.Calls), err)
	}
	// Searches for numbers of the day: whole, and by their last digits.
	n := 0
	search := func() (float64, error) {
		c := &found.Calls[n%len(found.Calls)]
		number := *c.Callee
		q := []string{"to:" + number, "to:*" + number[len(number)-6:], "callid:" + c.CallID}[n%3]
		n++
		start := time.Now()
		b, err := get(ctx, rt, token, "/calls?q="+url.QueryEscape(q)+"&"+span.Encode())
		took := float64(time.Since(start).Microseconds()) / 1000
		if err == nil && !bytes.Contains(b, []byte(c.CallUUID)) {
			err = fmt.Errorf("%s does not find its call", q)
		}
		return took, err
	}

	loadCtx, stopLoad := context.WithCancel(ctx)
	defer stopLoad()
	arrived := make(chan error, 1)
	routed := 0
	go func() { arrived <- arrive(loadCtx, rt, env.Profile.Rates.CollectorNewCPS, &routed) }()

	busy := rt.Metrics.Counter("collector_deep_search_busy_seconds_total") // milliseconds
	looked := rt.Metrics.Counter("collector_deep_search_calls_total", "read")
	var without, with []float64
	share, fullest := 0.0, 0.0
	var ran time.Duration
	turn := func(took *[]float64, deep bool) error {
		var ids []string
		if deep {
			var err error
			if ids, err = startDeep(ctx, rt, token, day); err != nil {
				return err
			}
		}
		if err := pause(ctx, deepSettle); err != nil {
			return err
		}
		type sample struct {
			at   time.Time
			busy uint64
		}
		var samples []sample
		var mu sync.Mutex
		sampling, stopSampling := context.WithCancel(ctx)
		var wg sync.WaitGroup
		wg.Go(func() {
			for pause(sampling, 100*time.Millisecond) == nil {
				mu.Lock()
				samples = append(samples, sample{time.Now(), busy.Value()})
				fullest = max(fullest, 100*rt.Queue.Fill())
				mu.Unlock()
			}
		})
		begin := time.Now()
		for time.Since(begin) < deepTurn {
			ms, err := search()
			if err == nil {
				*took = append(*took, ms)
				err = pause(ctx, 20*time.Millisecond)
			}
			if err != nil {
				stopSampling()
				return err
			}
		}
		stopSampling()
		wg.Wait()
		if !deep {
			return nil
		}
		// Every window of 10 s or a little more, by the times of its ends.
		first := 0
		for _, s := range samples {
			for first+1 < len(samples) && s.at.Sub(samples[first+1].at) >= 10*time.Second {
				first++
			}
			if d := s.at.Sub(samples[first].at); d >= 10*time.Second {
				share = max(share, float64(s.busy-samples[first].busy)/float64(d.Milliseconds())*100)
			}
		}
		ran += time.Since(begin)
		return endDeep(ctx, rt, token, ids)
	}
	for begin := time.Now(); time.Since(begin) < time.Duration(env.Profile.Rates.DurationS)*time.Second; {
		if err := errors.Join(turn(&without, false), turn(&with, true)); err != nil {
			return nil, err
		}
	}
	stopLoad()
	if err := <-arrived; err != nil {
		return nil, err
	}
	drops := 0.0
	for _, reason := range []string{"write_queue_full", "active_calls_cap"} {
		drops += float64(rt.Metrics.Counter("collector_drops_total", reason).Value())
	}
	before, after := percentile(without, 95), percentile(with, 95)
	perCall := float64(busy.Value()) / float64(max(looked.Value(), 1))
	fmt.Fprintf(os.Stderr, "bench: deep-search: %s; %d searches without it (p50 %.1f, p95 %.1f ms), %d with it (p50 %.1f, p95 %.1f ms); at most %.1f %% of a processor over 10 s; %d calls looked at in %s, %.3f ms busy each; %d calls arrived, write queue at most %.2f %% full, %.0f drops\n",
		about, len(without), percentile(without, 50), before, len(with), percentile(with, 50), after, share, looked.Value(), ran.Round(time.Second), perCall, routed, fullest, drops)
	return &deepResult{share: share, increase: max(after/before-1, 0) * 100, drops: drops}, nil
}

func pause(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// startDeep looks for a text that no message has, so that the whole day is
// read.

func post(ctx context.Context, rt *collector.Runtime, token, path string, body any, status int, answer any) error {
	var b []byte
	if body != nil {
		var err error
		if b, err = json.Marshal(body); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+rt.API.Addr().String()+api.Base+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != status {
		return fmt.Errorf("%s: %s", path, resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(answer)
}

// arrive sends short calls, seen by two nodes, until ctx ends.
func arrive(ctx context.Context, rt *collector.Runtime, perSecond int, routed *int) error {
	a, b := netip.MustParseAddrPort("192.0.2.10:5060"), netip.MustParseAddrPort("198.51.100.20:5060")
	for begin := time.Now(); pause(ctx, time.Until(begin.Add(time.Duration(*routed)*time.Second/time.Duration(perSecond)))) == nil; *routed++ {
		id := fmt.Sprintf("arrives-%d@example.com", *routed)
		head := fmt.Sprintf("\r\nVia: SIP/2.0/UDP 192.0.2.10;branch=z9hG4bK%d\r\nFrom: <sip:5550001@example.com>;tag=f\r\nTo: <sip:5550002@example.org>;tag=t\r\nCall-ID: %s\r\nCSeq: 1 ", *routed, id)
		for i, m := range []struct{ first, method string }{
			{"INVITE sip:5550002@example.org SIP/2.0", "INVITE"}, {"SIP/2.0 100 Trying", "INVITE"}, {"SIP/2.0 486 Busy Here", "INVITE"}, {"ACK sip:5550002@example.org SIP/2.0", "ACK"},
		} {
			src, dst := a, b
			if i == 1 || i == 2 {
				src, dst = b, a
			}
			for n := range 2 {
				at := time.Now().Add(time.Duration(5*i+n) * time.Millisecond)
				it, err := ingest.NewSIP(ingest.SourceAgent, fmt.Sprintf("bench-%d", n), at.UnixNano(), src, dst, agentv1.Transport_TRANSPORT_UDP, []byte(m.first+head+m.method+"\r\nContent-Length: 0\r\n\r\n"))
				if err == nil {
					err = rt.Router.Route(context.WithoutCancel(ctx), it)
				}
				if err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// startDeep queues deep searches that find nothing in the day. One works at
// a time, because they are of one token; the next takes over when it ends.
func startDeep(ctx context.Context, rt *collector.Runtime, token string, day storage.Date) (ids []string, err error) {
	for range deepQueued {
		var j api.DeepSearch
		if err := post(ctx, rt, token, "/deep-searches", api.DeepSearchRequest{From: day.String(), To: day.Add(1).String(), Text: "X-Campaign: 7731"}, http.StatusAccepted, &j); err != nil {
			return nil, err
		}
		ids = append(ids, j.ID)
	}
	return ids, nil
}

// endDeep cancels them, the last one first, and checks that one was working
// until now.
func endDeep(ctx context.Context, rt *collector.Runtime, token string, ids []string) error {
	calls := int64(0)
	for i := len(ids) - 1; i >= 0; i-- {
		var j api.DeepSearch
		if err := post(ctx, rt, token, "/deep-searches/"+ids[i]+"/cancel", nil, http.StatusOK, &j); err != nil {
			return err
		}
		if j.State == "finished" && i == len(ids)-1 {
			return errors.New("the deep searches ended before their turn: the day has too few calls")
		}
		if j.State != "cancelled" && j.State != "finished" || len(j.Skipped) > 0 {
			return fmt.Errorf("the deep search is %s, %v skipped", j.State, j.Skipped)
		}
		calls += int64(j.Progress.Calls)
	}
	if calls == 0 {
		return errors.New("the deep searches looked at no call")
	}
	return nil
}
