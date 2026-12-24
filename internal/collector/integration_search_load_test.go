// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && integration

package collector

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/collector/config"
)

// follower reads GET /live/events until its context ends.
type follower struct {
	calls  map[string]bool // that it was told of
	others map[string]int  // events that are not of a call
	err    error
}

func (r *apiRig) follow(ctx context.Context, token, q string, ready func()) *follower {
	f := &follower{calls: map[string]bool{}, others: map[string]int{}}
	defer sync.OnceFunc(ready)() // also when the stream fails
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+r.rt.API.Addr().String()+api.Base+"/live/events?q="+url.QueryEscape(q), nil)
	if err != nil {
		f.err = err
		return f
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.err = err
		return f
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		f.err = fmt.Errorf("status %d", resp.StatusCode)
		return f
	}
	event := ""
	lines := bufio.NewScanner(resp.Body)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		line := lines.Text()
		if name, ok := strings.CutPrefix(line, "event: "); ok {
			event = name
			continue
		}
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}
		if event != "call" {
			if event != "call_closed" && event != "call_left" {
				f.others[event]++
			}
			if event == "ready" {
				ready()
			}
			continue
		}
		var e struct {
			Call struct {
				UUID string `json:"call_uuid"`
			} `json:"call"`
		}
		if f.err = json.Unmarshal([]byte(data), &e); f.err != nil {
			return f
		}
		f.calls[e.Call.UUID] = true
	}
	if ctx.Err() == nil {
		f.err = fmt.Errorf("the stream ended: %v", lines.Err())
	}
	return f
}

// deepSearch starts one and returns it.
func (r *apiRig) deepSearch(ctx context.Context, token, body string) (j api.DeepSearch, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+r.rt.API.Addr().String()+api.Base+"/deep-searches", strings.NewReader(body))
	if err != nil {
		return j, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return j, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return j, err
	}
	if err := r.document.Check(http.MethodPost, "/deep-searches", resp.StatusCode, b); err != nil {
		return j, err
	}
	if err := json.Unmarshal(b, &j); err != nil || j.ID == "" {
		return j, fmt.Errorf("%d %s", resp.StatusCode, b)
	}
	return j, nil
}

func (r *apiRig) counter(t *testing.T, name string) (sum float64) {
	t.Helper()
	for line := range strings.Lines(r.metrics(t)) {
		if series, value, ok := strings.Cut(strings.TrimSpace(line), " "); ok && (series == name || strings.HasPrefix(series, name+"{")) {
			v, err := strconv.ParseFloat(value, 64)
			must(t, err)
			sum += v
		}
	}
	return sum
}

// Searches of several tokens, live streams and deep searches at the same
// time as many calls arrive: no message is dropped, every call is stored and
// reaches the streams, every search ends within its time limit plus one
// second, and deep searches keep to their share of a processor.
//
// Requirements: 004/FR-013, 004/FR-019, 004/FR-023
func TestSearchLoad(t *testing.T) {
	const (
		stored  = 4000 // calls before the load
		calls   = 5000 // during it
		lasts   = 20 * time.Second
		timeout = time.Second
	)
	r := newAPIRig(t, func(c *config.Config) {
		c.Log.Level = "info"
		c.Search.Timeout = config.Duration(timeout)
	})
	token := func(name string) string {
		return r.token(t, "aztarn collector api-token create --name "+name+" --permission calls.view --permission calls.view_raw --permission deep_search")
	}
	tokens := []string{token("one"), token("two"), token("three")}
	// Each token has a rate of requests.
	deep, counts := token("deep"), token("counts")
	enter := func(i int) error {
		status := "486 Busy Here"
		if i%5 == 0 {
			status = "503 Service Unavailable"
		}
		return refused(r.rt, time.Now(), fmt.Sprintf("load-%d@example.com", i), caller, fmt.Sprintf("11555%05d", i), status)
	}
	for i := range stored {
		must(t, enter(i))
	}
	written := func(n int) {
		t.Helper()
		eventually(t, "every call is stored", func() bool {
			if r.rt.Queue.Len() > 0 || r.counter(t, "collector_active_calls") > 0 {
				return false
			}
			time.Sleep(time.Second) //aztarn:allow-sleep stays under the rate of a token
			return r.found(t, counts, "") == n
		})
	}
	written(stored)

	// Live streams: one of every call, two of a part.
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	queries := []string{"", "to:*7", "node:edge-a"}
	followers := make([]*follower, len(queries))
	var streams, ready sync.WaitGroup
	ready.Add(len(queries))
	for i, q := range queries {
		streams.Go(func() { followers[i] = r.follow(ctx, tokens[i], q, sync.OnceFunc(ready.Done)) })
	}
	ready.Wait()

	// Searches: with an index, broad without a result, and counts.
	loaded := make(chan struct{})
	var work sync.WaitGroup
	paths := []string{"/calls?limit=500&last=24h&q=to:*0142", "/calls?last=24h&q=ua:" + url.QueryEscape(`"no such phone"`), "/aggregates/calls?last=1h&by=outcome"}
	searches := make([]int, len(paths)*len(tokens))
	slowest := make([]time.Duration, len(searches))
	for i := range searches {
		work.Go(func() {
			for {
				select {
				case <-loaded:
					return
				case <-time.After(200 * time.Millisecond): // under the rate of a token
				}
				begin := time.Now()
				status, b := r.ask(t, tokens[i/len(paths)], paths[i%len(paths)])
				// 429: too many at the same time, which is a limit and not a delay.
				if status != http.StatusOK && status != http.StatusTooManyRequests {
					t.Errorf("%s: %d %s", paths[i%len(paths)], status, b)
				}
				slowest[i] = max(slowest[i], time.Since(begin))
				if status == http.StatusOK {
					searches[i]++
				}
			}
		})
	}

	// Deep searches, one after another.
	busy, began := r.counter(t, "collector_deep_search_busy_seconds_total"), time.Now()
	deeps, share := 0, 0.0
	work.Go(func() {
		for {
			j, err := r.deepSearch(t.Context(), deep, `{"last": "1h", "text": "no such text"}`)
			if err != nil {
				t.Error(err)
				return
			}
			for j.EndedAt == nil {
				time.Sleep(200 * time.Millisecond) //aztarn:allow-sleep stays under the rate of a token
				status, b := r.ask(t, deep, "/deep-searches/"+j.ID)
				if status != http.StatusOK || json.Unmarshal(b, &j) != nil {
					t.Errorf("%d %s", status, b)
					return
				}
			}
			if j.State != "finished" || j.Progress.Calls < stored {
				t.Errorf("deep search: %+v", j)
			}
			deeps++
			select {
			case <-loaded:
				share = (r.counter(t, "collector_deep_search_busy_seconds_total") - busy) / time.Since(began).Seconds()
				return
			default:
			}
		}
	})

	entry, fill := time.Duration(0), 0.0
	start := time.Now()
	for i := range calls {
		if wait := time.Until(start.Add(lasts * time.Duration(i) / calls)); wait > 0 {
			time.Sleep(wait) //aztarn:allow-sleep calls arrive at a rate
		}
		at := time.Now()
		if err := enter(stored + i); err != nil {
			t.Error(err)
			break
		}
		entry = max(entry, time.Since(at))
		fill = max(fill, r.rt.Queue.Fill())
	}
	took := time.Since(start)
	close(loaded)
	work.Wait()
	written(stored + calls)
	time.Sleep(1500 * time.Millisecond) //aztarn:allow-sleep a call has at most one event per second
	stop()
	streams.Wait()

	if took > lasts+5*time.Second || entry > time.Second || fill > 0.1 {
		t.Errorf("%d calls entered in %s, one waited %s, and the write queue reached %.1f %%", calls, took, entry, 100*fill)
	}
	for i, n := range searches {
		if n < 10 || slowest[i] > timeout+time.Second {
			t.Errorf("%s: %d searches, the slowest took %s", paths[i%len(paths)], n, slowest[i])
		}
	}
	if deeps == 0 || share <= 0 || share > 0.55 {
		t.Errorf("%d deep searches used %.0f %% of a processor", deeps, 100*share)
	}
	for i, want := range []int{calls, calls / 10, calls} {
		if f := followers[i]; f.err != nil || len(f.calls) != want || f.others["gap"] > 0 || f.others["end"] > 0 {
			t.Errorf("stream of %q: %d calls, want %d; %v %v", queries[i], len(f.calls), want, f.others, f.err)
		}
	}
	if n := r.counter(t, "collector_drops_total"); n > 0 {
		t.Errorf("%.0f dropped", n)
	}
	t.Logf("%d calls in %s, slowest entry %s, write queue %.2f %%; searches %v, slowest %v; %d deep searches with %.0f %% of a processor",
		calls, took.Round(time.Millisecond), entry, 100*fill, searches, slowest, deeps, 100*share)
}
