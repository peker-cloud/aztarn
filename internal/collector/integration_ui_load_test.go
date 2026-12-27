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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/collector/config"
)

// signedIn returns the cookie of a session.
func (r *apiRig) signedIn(t *testing.T, token string) string {
	t.Helper()
	base := "http://" + r.rt.API.Addr().String()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+"/sign-in", strings.NewReader(url.Values{"token": {token}}.Encode()))
	must(t, err)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", base)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	resp, err := noRedirect.Do(req)
	must(t, err)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || len(resp.Cookies()) == 0 {
		t.Fatalf("sign in: %d", resp.StatusCode)
	}
	return resp.Cookies()[0].Name + "=" + resp.Cookies()[0].Value
}

var noRedirect = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// page asks for a page as a browser does.
func (r *apiRig) page(ctx context.Context, cookie, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+r.rt.API.Addr().String()+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Cookie", cookie)
	return noRedirect.Do(req)
}

// watch keeps a live panel open until its context ends, and returns how many
// updates of its rows it got.
func (r *apiRig) watch(ctx context.Context, cookie, q string) (updates int, err error) {
	resp, err := r.page(ctx, cookie, "/live/panel?size=50&q="+url.QueryEscape(q))
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("status %d", resp.StatusCode)
	}
	lines := bufio.NewScanner(resp.Body)
	lines.Buffer(nil, 4<<20)
	for lines.Scan() {
		if name, ok := strings.CutPrefix(lines.Text(), "event: "); ok && (name == "view" || name == "update") {
			updates++
		}
	}
	if ctx.Err() == nil {
		return updates, fmt.Errorf("the panel ended: %v", lines.Err())
	}
	return updates, nil
}

// Live panels, pages of every kind and deep searches at the same time as
// many calls arrive: no message is dropped, every call is stored, the panels
// stay open, and every page is answered in time.
//
// Requirements: 005/FR-030
func TestPagesUnderLoad(t *testing.T) {
	const (
		stored  = 2000 // calls before the load
		calls   = 5000 // during it
		lasts   = 20 * time.Second
		timeout = time.Second
		people  = 5
		panels  = 4 // of each, the limit
	)
	r := newAPIRig(t, func(c *config.Config) {
		c.Log.Level = "info"
		c.Search.Timeout = config.Duration(timeout)
	})
	token := func(name string) string {
		return r.token(t, "aztarn collector api-token create --name "+name+" --permission calls.view --permission calls.view_raw --permission deep_search --permission nodes.manage --permission settings.manage")
	}
	cookies := make([]string, people)
	for i := range cookies {
		cookies[i] = r.signedIn(t, token(fmt.Sprintf("person-%d", i)))
	}
	deep, counts := token("deep"), token("counts")
	enter := func(i int) error {
		return refused(r.rt, time.Now(), fmt.Sprintf("pages-%d@example.com", i), caller, fmt.Sprintf("11555%05d", i), "486 Busy Here")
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
	var some api.Calls
	_, b := r.ask(t, counts, "/calls?limit=2&last=1h")
	if err := json.Unmarshal(b, &some); err != nil || len(some.Calls) != 2 {
		t.Fatalf("%v %s", err, b)
	}
	one, two := some.Calls[0].CallUUID, some.Calls[1].CallUUID

	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	var open sync.WaitGroup
	updates := make([]int, people*panels)
	queries := []string{"", "to:*7", "node:edge-a", "from:1155550100", "-to:*3"}
	for i := range updates {
		open.Go(func() {
			q := queries[i%len(queries)]
			var err error
			if updates[i], err = r.watch(ctx, cookies[i%people], q); err != nil {
				t.Errorf("panel of %q: %v", q, err)
			}
		})
	}
	eventually(t, "every panel is open", func() bool { return r.counter(t, "collector_ui_panels") == people*panels })

	loaded := make(chan struct{})
	var work sync.WaitGroup
	at := func(d time.Duration) string { return url.QueryEscape(time.Now().Add(d).UTC().Format(time.RFC3339)) }
	kinds := []func() string{
		func() string { return "/live" },
		func() string { return "/search?q=to%3A*0142&from=" + at(-time.Hour) + "&to=" + at(0) },
		func() string { return "/calls/" + one },
		func() string { return "/compare?a=" + one + "&b=" + two },
		func() string { return "/deep-searches" },
		func() string { return "/nodes" },
		func() string { return "/system" },
	}
	answered, slowest := make([]int, len(kinds)), make([]time.Duration, len(kinds))
	for i, path := range kinds {
		work.Go(func() {
			for {
				select {
				case <-loaded:
					return
				case <-time.After(250 * time.Millisecond): // under the rate of a token
				}
				begin, p := time.Now(), path()
				resp, err := r.page(t.Context(), cookies[i%people], p)
				if err != nil {
					t.Error(err)
					return
				}
				body, err := io.ReadAll(resp.Body)
				resp.Body.Close()
				if resp.StatusCode != http.StatusOK || err != nil || !strings.Contains(string(body), "</html>") {
					t.Errorf("%s: %d %v", p, resp.StatusCode, err)
				}
				answered[i], slowest[i] = answered[i]+1, max(slowest[i], time.Since(begin))
			}
		})
	}
	deeps := 0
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
			deeps++
			select {
			case <-loaded:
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
		entry, fill = max(entry, time.Since(at)), max(fill, r.rt.Queue.Fill())
	}
	took := time.Since(start)
	close(loaded)
	work.Wait()
	if n := r.counter(t, "collector_ui_panels"); n != people*panels {
		t.Errorf("%.0f panels are open", n)
	}
	stop()
	open.Wait()
	written(stored + calls)

	if took > lasts+5*time.Second || entry > time.Second || fill > 0.1 {
		t.Errorf("%d calls entered in %s, one waited %s, and the write queue reached %.1f %%", calls, took, entry, 100*fill)
	}
	for i, n := range answered {
		if n < 10 || slowest[i] > timeout+time.Second {
			t.Errorf("%s: %d answers, the slowest after %s", kinds[i](), n, slowest[i])
		}
	}
	for i, n := range updates {
		if n < 5 {
			t.Errorf("panel of %q: %d updates", queries[i%len(queries)], n)
		}
	}
	if n := r.counter(t, "collector_drops_total"); n > 0 || deeps == 0 {
		t.Errorf("%.0f dropped, %d deep searches", n, deeps)
	}
	t.Logf("%d calls in %s, slowest entry %s, write queue %.2f %%; pages %v, slowest %v; updates %v; %d deep searches", calls, took.Round(time.Millisecond), entry, 100*fill, answered, slowest, updates, deeps)
}
