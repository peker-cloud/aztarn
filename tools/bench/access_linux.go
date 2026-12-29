// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/admin"
)

// sign-ins is collector-sustain while signInPeople people sign in at once, in
// each of signInRounds rounds (spec 008 SC-008). Each one is the hash of a
// password, which is what costs.
func init() {
	RegisterSystem(SystemBench{Name: "sign-ins", Named: true, Budgets: []string{"access.sign_in_drops", "access.sign_in_live"}, Run: func(ctx context.Context, env *SystemEnv) ([]Measurement, error) {
		s := &signIns{}
		out, err := sustain(ctx, env, s)
		if err != nil {
			return nil, err
		}
		return s.result(out)
	}})
}

const (
	signInPeople = 50
	signInRounds = 3
	signInEvery  = 15 * time.Second
)

type signIns struct {
	c         *benchCollector
	client    *http.Client
	names     []string
	passwords []string
	stop      context.CancelFunc
	wg        sync.WaitGroup

	mu    sync.Mutex
	took  []float64 // milliseconds
	err   error
	ended int // rounds
}

func (s *signIns) start(ctx context.Context, c *benchCollector) error {
	s.c = c
	s.client = &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport:     &http.Transport{MaxIdleConnsPerHost: signInPeople},
	}
	for i := range signInPeople {
		name := fmt.Sprintf("person-%d", i)
		b, err := admin.Query(ctx, c.sock, admin.Request{Cmd: admin.CmdUserCreateAdmin, Name: name})
		if err != nil {
			return err
		}
		var u admin.UserReply
		if err := json.Unmarshal(b, &u); err != nil {
			return err
		}
		s.names, s.passwords = append(s.names, name), append(s.passwords, u.OneTimePassword)
	}
	return nil
}

func (s *signIns) measure(on bool) {
	if !on {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.stop = cancel
	s.wg.Go(func() {
		for range signInRounds {
			if s.c.wait(ctx, signInEvery) != nil {
				return
			}
			var round sync.WaitGroup
			for i := range signInPeople {
				round.Go(func() {
					start := time.Now()
					err := s.enter(ctx, i)
					s.mu.Lock()
					defer s.mu.Unlock()
					s.took, s.err = append(s.took, float64(time.Since(start).Milliseconds())), errors.Join(s.err, err)
				})
			}
			round.Wait()
			s.mu.Lock()
			s.ended++
			s.mu.Unlock()
		}
	})
}

func (s *signIns) enter(ctx context.Context, i int) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+s.c.api+"/sign-in", strings.NewReader(url.Values{"name": {s.names[i]}, "password": {s.passwords[i]}}.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://"+s.c.api)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || len(resp.Cookies()) == 0 {
		return fmt.Errorf("%s does not sign in: %s", s.names[i], resp.Status)
	}
	return nil
}

func (s *signIns) end() {
	if s.stop != nil {
		s.stop()
	}
	s.wg.Wait()
}

func (s *signIns) result(load []Measurement) ([]Measurement, error) {
	if s.err != nil || s.ended != signInRounds {
		return nil, errors.Join(fmt.Errorf("%d rounds of sign-ins ended", s.ended), s.err)
	}
	of := map[string][]float64{}
	for _, m := range load {
		of[m.BudgetID] = m.Values
	}
	fmt.Fprintf(os.Stderr, "bench: sign-ins: %d rounds of %d people at once: p50 %.0f ms, the last one of a round at most %.0f ms; %.0f drops\n",
		signInRounds, signInPeople, median(s.took), percentile(s.took, 100), of["collector.sustain_drops"][0])
	return []Measurement{{BudgetID: "access.sign_in_drops", Values: of["collector.sustain_drops"]}, {BudgetID: "access.sign_in_live", Values: of["live.latency"]}}, nil
}
