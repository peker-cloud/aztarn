// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package status

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

// Requirements: 001/FR-025
func TestParseRequest(t *testing.T) {
	for line, ok := range map[string]bool{
		`{"v":1,"cmd":"status"}`:         true,
		`{"v":1,"cmd":"diag"}` + "\n":    true,
		`{"v":2,"cmd":"status"}`:         false,
		`{"v":1,"cmd":"reload"}`:         false,
		`{"v":1,"cmd":"status","x":1}`:   false,
		`{"v":1,"cmd":"status"} {"v":1}`: false,
		`not json`:                       false,
		``:                               false,
		`{"v":1,"cmd":"` + strings.Repeat("a", MaxRequest) + `"}`: false,
	} {
		if _, err := ParseRequest([]byte(line)); (err == nil) != ok {
			t.Errorf("%.40q: %v", line, err)
		}
	}
}

// serve starts a server on a temporary socket and returns its path.
func serve(t *testing.T, s *Server) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "s.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Skipf("unix sockets: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Serve(ctx, ln); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return path
}

func handler(cmd string) (any, error) {
	if cmd == CmdDiag {
		return map[string]any{"v": 1, "diag": true}, nil
	}
	return &Snapshot{V: Version, Version: "0.0.0-test", Capture: []Interface{}, HEP: []HEP{}}, nil
}

// One request per connection: the server answers one line and closes.
//
// Requirements: 001/FR-025
func TestOneRequestPerConnection(t *testing.T) {
	path := serve(t, &Server{Handle: handler})
	c, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	io.WriteString(c, `{"v":1,"cmd":"status"}`+"\n"+`{"v":1,"cmd":"diag"}`+"\n")
	r := bufio.NewReader(c)
	line, err := r.ReadString('\n')
	if err != nil || !strings.Contains(line, `"version":"0.0.0-test"`) {
		t.Fatalf("%q %v", line, err)
	}
	if rest, err := r.ReadString('\n'); err != io.EOF || rest != "" {
		t.Errorf("second answer %q %v", rest, err)
	}
	// A bad request gets an error reply, never a snapshot.
	c2, _ := net.Dial("unix", path)
	defer c2.Close()
	io.WriteString(c2, "{\"v\":1,\"cmd\":\"reboot\"}\n")
	b, _ := io.ReadAll(c2)
	var e ErrorReply
	if json.Unmarshal(b, &e) != nil || e.Error == "" {
		t.Errorf("bad request answered %q", b)
	}
}

// A connection that sends nothing is closed after the 1 s timeout; at most
// 4 connections are served at once and a fifth is closed at once.
//
// Requirements: 001/FR-025
func TestTimeoutAndConcurrency(t *testing.T) {
	path := serve(t, &Server{Handle: handler})
	var idle []net.Conn
	for range MaxConns {
		c, err := net.Dial("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		idle = append(idle, c)
	}
	time.Sleep(100 * time.Millisecond) //aztarn:allow-sleep lets the server accept the idle connections
	fifth, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer fifth.Close()
	fifth.SetDeadline(time.Now().Add(500 * time.Millisecond))
	io.WriteString(fifth, `{"v":1,"cmd":"status"}`+"\n")
	if b, err := io.ReadAll(fifth); len(b) != 0 || (err != nil && !errors.Is(err, os.ErrDeadlineExceeded) && !isReset(err)) {
		t.Errorf("fifth connection answered %q %v", b, err)
	} else if errors.Is(err, os.ErrDeadlineExceeded) {
		t.Error("fifth connection was not closed at once")
	}
	start := time.Now()
	idle[0].SetDeadline(time.Now().Add(3 * time.Second))
	if b, err := io.ReadAll(idle[0]); len(b) != 0 || err != nil && !isReset(err) {
		t.Errorf("idle connection: %q %v", b, err)
	}
	if d := time.Since(start); d > 1500*time.Millisecond {
		t.Errorf("idle connection closed after %v", d)
	}
	// The slots are free again.
	time.Sleep(200 * time.Millisecond) //aztarn:allow-sleep the other idle connections time out too
	if _, err := Query(context.Background(), path, CmdStatus); err != nil {
		t.Errorf("after timeouts: %v", err)
	}
}

func isReset(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "reset") || strings.Contains(err.Error(), "forcibly closed"))
}

// Requirements: 001/FR-025
func TestQueryErrors(t *testing.T) {
	if _, err := Query(context.Background(), filepath.Join(t.TempDir(), "none.sock"), CmdStatus); !errors.Is(err, ErrUnavailable) {
		t.Errorf("missing socket: %v", err)
	}
	path := serve(t, &Server{Handle: handler, Authorize: func(net.Conn) error { return errors.New("not in group") }})
	if _, err := Query(context.Background(), path, CmdStatus); !errors.Is(err, ErrDenied) {
		t.Errorf("refused peer: %v", err)
	}
}

// contractKeys returns the key paths of the response example in
// contracts/cli.md (arrays contribute their first element).
func contractKeys(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile("../../../specs/001-capture-agent/contracts/cli.md")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile("(?s)Response \\(one line of JSON\\):\\s*```json\\n(.*?)```").FindSubmatch(b)
	if m == nil {
		t.Fatal("no response example in the contract")
	}
	// The example shows alternatives as "a|b"; they are strings anyway.
	var v any
	if err := json.Unmarshal(m[1], &v); err != nil {
		t.Fatalf("contract example: %v", err)
	}
	return keyPaths("", v)
}

func keyPaths(prefix string, v any) []string {
	var out []string
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			p := prefix + "." + k
			out = append(out, p)
			out = append(out, keyPaths(p, e)...)
		}
	case []any:
		if len(x) > 0 {
			if _, isTable := x[0].(float64); !isTable {
				out = append(out, keyPaths(prefix+"[]", x[0])...)
			}
		}
	}
	sort.Strings(out)
	return out
}

// A full snapshot has exactly the keys of the contract; unknown values
// are null, never 0.
//
// Requirements: 001/FR-025
func TestSnapshotSchema(t *testing.T) {
	full := &Snapshot{
		V: 1, Version: "1.0.0", NodeID: Ptr("n"), BootID: "b", Enrollment: "enrolled",
		Connection: Connection{State: "connected", Collector: Ptr("c"), Index: Ptr(0), ProtocolVersion: Ptr(uint32(1)), Since: Ptr("t"), LastError: Ptr("AZ-1020")},
		Capture:    []Interface{{Interface: "eth0", State: "up", PacketsPerS: &Rates{}, KernelDrops: Ptr(uint64(0))}},
		Queue:      Queue{OldestAgeS: Ptr(0.0)},
		Clock:      Clock{Synchronized: Ptr(true), EstimatedErrorUs: Ptr(int64(0)), CollectorOffsetMs: Ptr(0.0), RoundTripMs: Ptr(0.0)},
		HEP:        []HEP{{Name: "migration"}},
		Resources:  Resources{CPUPercentCore: Ptr(0.0), RSSBytes: Ptr(uint64(0))},
	}
	b, _ := json.Marshal(full)
	var got any
	json.Unmarshal(b, &got)
	want := contractKeys(t)
	if g := keyPaths("", got); strings.Join(g, "\n") != strings.Join(want, "\n") {
		t.Errorf("keys differ\ngot:  %v\nwant: %v", g, want)
	}

	// Nothing known: every nullable field is null.
	b, _ = json.Marshal(&Snapshot{V: 1, Capture: []Interface{{Interface: "eth0", State: "down"}}, HEP: []HEP{}})
	for _, k := range []string{
		`"node_id":null`, `"collector":null`, `"protocol_version":null`, `"last_error":null`,
		`"packets_per_s":null`, `"kernel_drops":null`, `"oldest_age_s":null`, `"synchronized":null`,
		`"collector_offset_ms":null`, `"last_step":null`, `"cpu_percent_core":null`, `"rss_bytes":null`,
	} {
		if !strings.Contains(string(b), k) {
			t.Errorf("missing %s in %s", k, b)
		}
	}
	if strings.Contains(string(b), `"offered_versions"`) {
		t.Error("offered_versions outside AZ-1021")
	}
}
