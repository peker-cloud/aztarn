// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && integration

package agent

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/enroll/enrolltest"
	"github.com/peker-cloud/aztarn/internal/agent/transport"
	"github.com/peker-cloud/aztarn/internal/cli"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

const agentChildEnv = "AZTARN_AGENT_CHILD_CONFIG"

// TestMain lets the test binary run `aztarn agent run` as a child
// process, so the agent's sockets are separate from the test collector's.
func TestMain(m *testing.M) {
	if path := os.Getenv(agentChildEnv); path != "" {
		ctx, stop := context.WithCancel(context.Background())
		go func() {
			sig := make(chan os.Signal, 1)
			signal.Notify(sig, syscall.SIGTERM, os.Interrupt)
			<-sig
			stop()
		}()
		os.Exit(cli.Main(ctx, &cli.Env{Stdout: os.Stdout, Stderr: os.Stderr, Loc: i18n.For("en")}, []string{"agent", "run", "--config", path}))
	}
	if sock := os.Getenv(statusClientEnv); sock != "" {
		// A status client run as another user (integration_status_test.go).
		args := []string{"agent", "status", "--socket", sock}
		if os.Getenv(statusClientJSON) != "" {
			args = append(args, "--json")
		}
		os.Exit(cli.Main(context.Background(), &cli.Env{Stdout: os.Stdout, Stderr: os.Stderr, Loc: i18n.For("en")}, args))
	}
	// A fresh network namespace starts with lo down.
	exec.Command("ip", "link", "set", "lo", "up").Run()
	os.Exit(m.Run())
}

// socketInodes returns the socket inodes of a process.
func socketInodes(t *testing.T, pid int) map[string]bool {
	t.Helper()
	fds, err := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, fd := range fds {
		l, err := os.Readlink(fmt.Sprintf("/proc/%d/fd/%s", pid, fd.Name()))
		if err == nil && strings.HasPrefix(l, "socket:[") {
			out[strings.TrimSuffix(strings.TrimPrefix(l, "socket:["), "]")] = true
		}
	}
	return out
}

// procNet returns (state, inode) of every entry in /proc/net/<name>.
func procNet(t *testing.T, name string) [][2]string {
	t.Helper()
	f, err := os.Open("/proc/net/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out [][2]string
	sc := bufio.NewScanner(f)
	sc.Scan() // header
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) > 9 {
			out = append(out, [2]string{fs[3], fs[9]})
		}
	}
	return out
}

// The agent enrolls, connects and runs with no listening TCP socket and
// no UDP or raw IP socket at all; a TCP and UDP scan of every port of the
// namespace's addresses finds nothing answered by the agent (SC-003).
//
// Requirements: 001/FR-017, 001/FR-024
func TestNoInboundSockets(t *testing.T) {
	run(t, "ip", "link", "set", "lo", "up")
	srv := enrolltest.New(t)
	dir := t.TempDir()
	idDir := filepath.Join(dir, "identity")
	cfgPath := filepath.Join(dir, "agent.yaml")
	cfg := fmt.Sprintf(`collector:
  addresses: [%q]
  server_name: collector.example.com
identity:
  dir: %s
enrollment:
  token: %s
capture:
  interfaces: [lo]
status:
  socket: %s
run:
  user: root
`, srv.Addr, idDir, srv.Token(time.Now().Add(time.Hour)).Encode(), filepath.Join(dir, "agent.sock"))
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), agentChildEnv+"="+cfgPath)
	var logs strings.Builder
	cmd.Stderr = &logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cmd.Process.Signal(syscall.SIGTERM)
		cmd.Wait()
	}()
	deadline := time.Now().Add(20 * time.Second)
	for srv.Connected() == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("agent did not connect:\n%s", logs.String())
		}
		time.Sleep(50 * time.Millisecond) //aztarn:allow-sleep waits for a real process to enroll and connect
	}
	for _, f := range []string{transport.KeyFile, transport.CertFile, transport.CAFile} {
		if st, err := os.Stat(filepath.Join(idDir, f)); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", f, st.Mode().Perm(), err)
		}
	}
	if st, _ := os.Stat(idDir); st.Mode().Perm() != 0o700 {
		t.Errorf("identity directory mode %v", st.Mode().Perm())
	}

	mine := socketInodes(t, cmd.Process.Pid)
	if len(mine) == 0 {
		t.Fatal("the agent has no sockets")
	}
	for _, name := range []string{"tcp", "tcp6"} {
		for _, e := range procNet(t, name) {
			if mine[e[1]] && e[0] == "0A" {
				t.Errorf("/proc/net/%s: the agent listens (inode %s)", name, e[1])
			}
		}
	}
	for _, name := range []string{"udp", "udp6", "raw", "raw6"} {
		for _, e := range procNet(t, name) {
			if mine[e[1]] {
				t.Errorf("/proc/net/%s: the agent holds inode %s", name, e[1])
			}
		}
	}

	_, collectorPort, _ := net.SplitHostPort(srv.Addr)
	for _, host := range []string{"127.0.0.1", "::1"} {
		open := scan(host, "tcp")
		for _, p := range open {
			if strconv.Itoa(p) != collectorPort || host != "127.0.0.1" {
				t.Errorf("tcp %s:%d answers", host, p)
			}
		}
		for _, p := range scan(host, "udp") {
			t.Errorf("udp %s:%d does not refuse", host, p)
		}
	}
	if !t.Failed() {
		t.Logf("agent sockets %d; scanned 2×65535 TCP and UDP ports", len(mine))
	}
}

// scan returns the ports of host that answer: TCP ports that accept a
// connection, UDP ports that do not refuse a datagram (on loopback the
// kernel does not rate-limit the ICMP port-unreachable answers).
func scan(host, network string) []int {
	ports := make(chan int, 1024)
	var mu sync.Mutex
	var open []int
	var wg sync.WaitGroup
	for range 256 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range ports {
				addr := net.JoinHostPort(host, strconv.Itoa(p))
				if probe(network, addr) {
					mu.Lock()
					open = append(open, p)
					mu.Unlock()
				}
			}
		}()
	}
	for p := 1; p <= 65535; p++ {
		ports <- p
	}
	close(ports)
	wg.Wait()
	if network == "tcp" {
		return open
	}
	// A datagram to a port that one of the concurrent probes holds as its
	// own source port reaches that probe instead of being refused: probe
	// such ports again, one at a time.
	var again []int
	for _, p := range open {
		if probe(network, net.JoinHostPort(host, strconv.Itoa(p))) {
			again = append(again, p)
		}
	}
	return again
}

func probe(network, addr string) bool {
	c, err := net.DialTimeout(network, addr, time.Second)
	if err != nil {
		return false
	}
	defer c.Close()
	if network == "tcp" {
		return true
	}
	c.SetDeadline(time.Now().Add(300 * time.Millisecond))
	if _, err := c.Write([]byte("x")); err != nil {
		return !errors.Is(err, syscall.ECONNREFUSED)
	}
	_, err = c.Read(make([]byte, 16))
	return !errors.Is(err, syscall.ECONNREFUSED)
}
