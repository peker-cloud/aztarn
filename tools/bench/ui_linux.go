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
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/admin"
)

// ui-panels is collector-sustain with open live panels (spec 005 SC-002,
// SC-009). It runs twice. In the first run nobody opens a panel: its peak
// memory is what the load alone needs, which grows during a run. In the
// second one, parts without panels alternate with parts with them, so the
// processor time of both is that of the same load and state of the host.
func init() {
	RegisterSystem(SystemBench{Name: "ui-panels", Named: true, Budgets: []string{"ui.panels_cpu", "ui.panels_rss", "ui.panels_p95", "ui.panels_drops"}, Run: func(ctx context.Context, env *SystemEnv) ([]Measurement, error) {
		part := sustainWindow(env) / (2 * panelRounds)
		alone, p := &panelClients{part: part}, &panelClients{part: part, open: panelsOpen}
		if p.part < 3*panelSettle {
			return nil, fmt.Errorf("ui-panels: a window of at least %v is needed", 6*panelRounds*panelSettle)
		}
		if _, err := sustain(ctx, env, alone); err != nil {
			return nil, err
		}
		if alone.err != nil {
			return nil, alone.err
		}
		out, err := sustain(ctx, env, p)
		if err != nil {
			return nil, err
		}
		return p.result(out, alone.peak)
	}})
}

const (
	panelsOpen   = 20
	panelTokens  = 5 // 4 streams each, the default limit
	panelRounds  = 3
	panelSettle  = 3 * time.Second // after opening or closing, not measured
	panelMinimum = 100             // new calls that the panels must see
)

// panelQueries are asked in turn. A call matches from its first message on.
var panelQueries = []string{"", "node:bench-1", "from:*7", "to:*3", "src:192.0.2.0/25 -node:bench-3"}

type panelClients struct {
	part    time.Duration
	open    int // panels
	c       *benchCollector
	client  *http.Client
	cookies []string
	stop    context.CancelFunc
	wg      sync.WaitGroup
	clock   *clockSteps

	mu            sync.Mutex
	delay, raw    delayHist
	events, size  int
	without, with []float64 // percent of one core
	peak          uint64    // memory
	err           error
}

// start signs in.
func (p *panelClients) start(ctx context.Context, c *benchCollector) error {
	ctx, p.stop = context.WithCancel(ctx)
	p.c, p.clock = c, newClockSteps()
	p.wg.Go(func() { p.clock.run(ctx) })
	p.client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for i := range panelTokens {
		reply, err := admin.Query(ctx, c.sock, admin.Request{Cmd: admin.CmdAPITokenCreate, Name: fmt.Sprintf("bench-%d", i)})
		if err != nil {
			return err
		}
		var tok admin.APITokenReply
		if err := json.Unmarshal(reply, &tok); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+c.api+"/sign-in", strings.NewReader(url.Values{"token": {tok.Token}}.Encode()))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", "http://"+c.api)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		resp, err := p.client.Do(req)
		if err != nil {
			return err
		}
		resp.Body.Close()
		if len(resp.Cookies()) == 0 {
			return fmt.Errorf("sign in: status %d without a session", resp.StatusCode)
		}
		p.cookies = append(p.cookies, resp.Cookies()[0].Name+"="+resp.Cookies()[0].Value)
	}
	return nil
}

// measure runs the parts, until the last one ends.
func (p *panelClients) measure(on bool) {
	if !on {
		return
	}
	p.wg.Go(func() {
		err := p.rounds()
		p.mu.Lock()
		p.err = errors.Join(p.err, err)
		p.mu.Unlock()
	})
}

func (p *panelClients) rounds() error {
	proc := ProcOf(p.c.cmd.Process.Pid)
	busy := func() (float64, error) {
		if err := p.c.wait(context.Background(), panelSettle); err != nil {
			return 0, err
		}
		ticks := func() (uint64, error) {
			b, err := proc.Stat()
			if err != nil {
				return 0, err
			}
			return ParseStatTicks(b)
		}
		from, err := ticks()
		if err != nil {
			return 0, err
		}
		begin := time.Now()
		// The last part ends before the window does.
		if err := p.c.wait(context.Background(), p.part-panelSettle-time.Second); err != nil {
			return 0, err
		}
		to, err := ticks()
		return CPUPercent(to-from, time.Since(begin)), err
	}
	for range panelRounds {
		v, err := busy()
		if err != nil {
			return err
		}
		p.without = append(p.without, v)
		ctx, leave := context.WithCancel(context.Background())
		var open sync.WaitGroup
		var ended atomic.Bool
		for n := range p.open {
			open.Go(func() {
				if err := p.follow(ctx, p.cookies[n%panelTokens], panelQueries[n%len(panelQueries)]); err != nil && ctx.Err() == nil {
					ended.Store(true)
					p.mu.Lock()
					p.err = errors.Join(p.err, err)
					p.mu.Unlock()
				}
			})
		}
		v, err = busy()
		leave()
		open.Wait()
		if err != nil || ended.Load() {
			return err
		}
		p.with = append(p.with, v)
	}
	b, err := proc.Status()
	if err != nil {
		return err
	}
	p.peak, err = ParseVmHWM(b)
	return err
}

func (p *panelClients) follow(ctx context.Context, cookie, q string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+p.c.api+"/live/panel?size=50&q="+url.QueryEscape(q), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Cookie", cookie)
	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return fmt.Errorf("live panel: status %d: %s", resp.StatusCode, b)
	}
	var delay, raw delayHist
	events, size, name := 0, 0, ""
	defer func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.delay.join(&delay)
		p.raw.join(&raw)
		p.events, p.size = p.events+events, p.size+size
	}()
	seen := map[string]bool{}
	in := bufio.NewReaderSize(resp.Body, 256<<10)
	for {
		line, err := in.ReadBytes('\n')
		if err != nil {
			return fmt.Errorf("a panel ended: %w", err)
		}
		size += len(line)
		if s, ok := bytes.CutPrefix(line, []byte("event: ")); ok {
			name = string(bytes.TrimSpace(s))
			events++
		}
		data, ok := bytes.CutPrefix(line, []byte("data: "))
		if !ok || name != "view" && name != "update" {
			continue
		}
		var e struct {
			Rows []struct {
				ID      string    `json:"id"`
				FirstAt time.Time `json:"first_at"`
			} `json:"rows"`
		}
		if err := json.Unmarshal(data, &e); err != nil {
			return err
		}
		for _, r := range e.Rows {
			if !seen[r.ID] && name == "update" {
				delay.add(p.clock.since(r.FirstAt))
				raw.add(time.Since(r.FirstAt))
			}
			seen[r.ID] = true
		}
	}
}

func (p *panelClients) end() {
	if p.stop != nil {
		p.stop()
	}
	p.wg.Wait()
}

func (p *panelClients) result(load []Measurement, alone uint64) ([]Measurement, error) {
	if p.err != nil {
		return nil, p.err
	}
	if p.delay.N < panelMinimum || len(p.with) != panelRounds {
		return nil, fmt.Errorf("the panels saw %d new calls in %d parts", p.delay.N, len(p.with))
	}
	drops := 0.0
	for _, m := range load {
		if m.BudgetID == "collector.sustain_drops" {
			drops = m.Values[0]
		}
	}
	more := make([]float64, panelRounds)
	for i := range more {
		more[i] = p.with[i] - p.without[i]
	}
	memory := float64(int64(p.peak)-int64(alone)) / (1 << 20)
	fmt.Fprintf(os.Stderr, "bench: ui-panels: %d panels with %d filters; processor without %.0f and with %.0f %% of one core, by part; peak memory %d MiB, and %d without panels; %d events of %d bytes on average; new calls on the panel p50 %.0f, p95 %.0f, p99 %.0f ms after the capture; %.0f drops%s\n",
		panelsOpen, len(panelQueries), p.without, p.with, p.peak>>20, alone>>20, p.events, p.size/max(p.events, 1), p.delay.percentile(50), p.delay.percentile(95), p.delay.percentile(99), drops, p.clock.note(&p.raw))
	return []Measurement{
		{BudgetID: "ui.panels_cpu", Values: []float64{max(median(more), 0)}},
		{BudgetID: "ui.panels_rss", Values: []float64{max(memory, 0)}},
		{BudgetID: "ui.panels_p95", Values: []float64{p.delay.percentile(95)}},
		{BudgetID: "ui.panels_drops", Values: []float64{drops}},
	}, nil
}
