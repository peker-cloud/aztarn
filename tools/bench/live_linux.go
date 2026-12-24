// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
)

// live-api is collector-sustain with subscribers of GET /live/events (spec
// 004 SC-009). The delay goes from the capture of the newest message of an
// event until a client has the event.
func init() {
	RegisterSystem(SystemBench{Name: "live-api", Named: true, Budgets: []string{"api.live_p95"}, Run: func(ctx context.Context, env *SystemEnv) ([]Measurement, error) {
		l := &liveClients{}
		if _, err := sustain(ctx, env, l); err != nil {
			return nil, err
		}
		return l.result()
	}})
}

const (
	liveSubscribers = 100
	liveTokens      = 25 // 4 streams each, the default limit
)

// liveQueries are asked in turn: every call, calls of one node, of a caller,
// in a state, from a block.
var liveQueries = []string{"", "node:bench-1", "from:*7", "state:confirmed node:bench-2", "src:192.0.2.0/25 -node:bench-3"}

type liveClients struct {
	on     atomic.Bool
	stop   context.CancelFunc
	wg     sync.WaitGroup
	mu     sync.Mutex
	all    delayHist
	raw    delayHist // with the steps of the clock
	clock  *clockSteps
	events int
	bytes  int
	gaps   int
	err    error
}

// start opens the streams and waits until each has its current calls.
func (l *liveClients) start(ctx context.Context, c *benchCollector) error {
	ctx, l.stop = context.WithCancel(ctx)
	l.clock = newClockSteps()
	l.wg.Go(func() { l.clock.run(ctx) })
	client := &http.Client{Transport: &http.Transport{MaxConnsPerHost: 0}}
	ready := make(chan struct{}, liveSubscribers)
	for i := range liveTokens {
		reply, err := admin.Query(ctx, c.sock, admin.Request{Cmd: admin.CmdAPITokenCreate, Name: fmt.Sprintf("bench-%d", i)})
		if err != nil {
			return err
		}
		var tok admin.APITokenReply
		if err := json.Unmarshal(reply, &tok); err != nil {
			return err
		}
		for j := range liveSubscribers / liveTokens {
			q := liveQueries[(i*liveSubscribers/liveTokens+j)%len(liveQueries)]
			l.wg.Go(func() {
				if err := l.follow(ctx, client, c.api, tok.Token, q, ready); err != nil && ctx.Err() == nil {
					l.mu.Lock()
					l.err = errors.Join(l.err, err)
					l.mu.Unlock()
				}
			})
		}
	}
	deadline := time.After(20 * time.Second)
	for range liveSubscribers {
		select {
		case <-ready:
		case <-deadline:
			l.mu.Lock()
			defer l.mu.Unlock()
			return fmt.Errorf("the streams are not ready: %w", l.err)
		}
	}
	return nil
}

func (l *liveClients) follow(ctx context.Context, client *http.Client, addr, token, q string, ready chan<- struct{}) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+api.Base+"/live/events?q="+url.QueryEscape(q), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("live events: status %d", resp.StatusCode)
	}
	var h, raw delayHist
	events, size, gaps := 0, 0, 0
	defer func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.all.join(&h)
		l.raw.join(&raw)
		l.events, l.bytes, l.gaps = l.events+events, l.bytes+size, l.gaps+gaps
	}()
	mark := []byte(`"corrected_at":"`)
	in := bufio.NewReaderSize(resp.Body, 64<<10)
	for {
		line, err := in.ReadSlice('\n')
		if err != nil {
			return fmt.Errorf("a stream ended: %w", err)
		}
		if bytes.Equal(line, []byte("event: ready\n")) {
			ready <- struct{}{}
		}
		if !l.on.Load() {
			continue
		}
		size += len(line)
		switch {
		case bytes.Equal(line, []byte("event: gap\n")):
			gaps++
		case bytes.HasPrefix(line, []byte("event: ")):
			events++
		case bytes.HasPrefix(line, []byte("data: ")):
			var newest time.Time
			for rest := line; ; {
				i := bytes.Index(rest, mark)
				if i < 0 {
					break
				}
				rest = rest[i+len(mark):]
				at, err := time.Parse(time.RFC3339Nano, string(rest[:max(bytes.IndexByte(rest, '"'), 0)]))
				if err != nil {
					return err
				}
				if at.After(newest) {
					newest = at
				}
			}
			if !newest.IsZero() {
				h.add(l.clock.since(newest))
				raw.add(time.Since(newest))
			}
		}
	}
}

func (h *delayHist) join(o *delayHist) {
	for i, n := range o.Counts {
		h.Counts[i] += n
	}
	h.N += o.N
}

func (l *liveClients) measure(on bool) { l.on.Store(on) }

func (l *liveClients) end() {
	if l.stop != nil {
		l.stop()
	}
	l.wg.Wait()
}

func (l *liveClients) result() ([]Measurement, error) {
	if l.err != nil {
		return nil, l.err
	}
	if l.all.N == 0 {
		return nil, errors.New("no subscriber saw a new message")
	}
	fmt.Fprintf(os.Stderr, "bench: live-api: %d subscribers of %d tokens got %d events of %d bytes on average, %d with new messages (p50 %.0f, p95 %.0f, p99 %.0f ms after the capture), %d gaps%s\n",
		liveSubscribers, liveTokens, l.events, l.bytes/max(l.events, 1), l.all.N, l.all.percentile(50), l.all.percentile(95), l.all.percentile(99), l.gaps, l.clock.note(&l.raw))
	return []Measurement{{BudgetID: "api.live_p95", Values: []float64{l.all.percentile(95)}}}, nil
}
