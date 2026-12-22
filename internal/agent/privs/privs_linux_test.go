// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && integration

package privs

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// These tests run as root of a user namespace (unshare -rn), where the
// process holds every capability. Drop cannot be undone, so each case runs
// in a child process.

const childEnv = "AZTARN_PRIVS_CHILD"

type childResult struct {
	Err     string
	Report  *Report
	Threads []map[string]string // selected /proc/self/task/*/status fields
}

func TestMain(m *testing.M) {
	if os.Getenv(childEnv) != "" {
		child(os.Getenv("AZTARN_PRIVS_USER"))
		return
	}
	os.Exit(m.Run())
}

func child(user string) {
	// Several OS threads exist before the drop; every one must end reduced.
	for range 4 {
		go func() {
			runtime.LockOSThread()
			time.Sleep(time.Hour) //aztarn:allow-sleep keeps an OS thread alive during the check
		}()
	}
	time.Sleep(50 * time.Millisecond) //aztarn:allow-sleep lets the threads start
	res := childResult{}
	rep, err := Drop(user)
	res.Report = rep
	if err != nil {
		res.Err = err.Error()
	}
	tasks, _ := filepath.Glob("/proc/self/task/*/status")
	for _, p := range tasks {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		fields := map[string]string{}
		for _, l := range strings.Split(string(b), "\n") {
			k, v, ok := strings.Cut(l, ":")
			if ok {
				switch k {
				case "CapInh", "CapPrm", "CapEff", "CapBnd", "CapAmb", "NoNewPrivs", "Uid", "Gid":
					fields[k] = strings.TrimSpace(v)
				}
			}
		}
		res.Threads = append(res.Threads, fields)
	}
	json.NewEncoder(os.Stdout).Encode(res)
}

func runChild(t *testing.T, user string) childResult {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), childEnv+"=1", "AZTARN_PRIVS_USER="+user)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("child: %v", err)
	}
	var res childResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("child output %q: %v", out, err)
	}
	return res
}

// capNetRaw is the capability mask with only CAP_NET_RAW (bit 13).
var capNetRaw = fmt.Sprintf("%016x", 1<<13)

// Requirements: 001/FR-027
func TestDrop(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root of a user namespace: run under unshare -rn")
	}
	res := runChild(t, "")
	if res.Err != "" {
		t.Fatal(res.Err)
	}
	if !res.Report.BoundingReduced {
		t.Error("bounding set not reduced")
	}
	if len(res.Threads) < 2 {
		t.Fatalf("checked %d threads", len(res.Threads))
	}
	for i, th := range res.Threads {
		want := map[string]string{
			"CapPrm": capNetRaw, "CapEff": capNetRaw, "CapBnd": capNetRaw,
			"CapInh": "0000000000000000", "CapAmb": "0000000000000000", "NoNewPrivs": "1",
		}
		for k, v := range want {
			if th[k] != v {
				t.Errorf("thread %d: %s = %s, want %s", i, k, th[k], v)
			}
		}
	}
}

// Started as root with run.user set, the process switches user and keeps
// only CAP_NET_RAW.
//
// Requirements: 001/FR-027
func TestDropSwitchesUser(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root of a user namespace: run under unshare -rn")
	}
	m, _ := os.ReadFile("/proc/self/uid_map")
	if lines := strings.Split(strings.TrimSpace(string(m)), "\n"); len(lines) == 1 && strings.HasSuffix(strings.TrimSpace(lines[0]), " 1") {
		t.Skip("the user namespace maps a single user; a user switch needs a range (newuidmap)")
	}
	res := runChild(t, "nobody")
	if res.Err != "" {
		t.Fatal(res.Err)
	}
	if !res.Report.UserSwitched || res.Report.UID == 0 {
		t.Fatalf("report %+v", res.Report)
	}
	for i, th := range res.Threads {
		if th["CapEff"] != capNetRaw || th["CapPrm"] != capNetRaw || strings.HasPrefix(th["Uid"], "0") {
			t.Errorf("thread %d: %v", i, th)
		}
	}
}
