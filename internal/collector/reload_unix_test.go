// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build unix

package collector

import (
	"context"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
)

// SIGHUP reloads the running collector.
//
// Requirements: 002/FR-031
func TestSIGHUP(t *testing.T) {
	cfg, path := testConfig(t, "")
	var logs syncBuf
	rt, err := New(cfg, path, &logs, clock.Real())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- rt.Serve(ctx) }()
	defer func() { cancel(); <-done }()
	<-rt.StartedC()
	y, _ := os.ReadFile(path)
	if err := os.WriteFile(path, append(y, "limits: {active_calls: 99}\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); rt.Config().Limits.ActiveCalls != 99 || !strings.Contains(logs.String(), "configuration reloaded"); {
		if time.Now().After(end) {
			t.Fatalf("not reloaded:\n%s", logs.String())
		}
		time.Sleep(5 * time.Millisecond) //aztarn:allow-sleep waits for a signal to reach the running collector
	}
}
