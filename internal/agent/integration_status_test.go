// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && integration

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/peker-cloud/aztarn/internal/agent/enroll/enrolltest"
	"github.com/peker-cloud/aztarn/internal/agent/status"
	"github.com/peker-cloud/aztarn/internal/cli"
)

const (
	statusClientEnv  = "AZTARN_STATUS_CLIENT"
	statusClientJSON = "AZTARN_STATUS_JSON"
	// UIDs with no account: the kernel needs no passwd entry for them.
	memberUID = 64001
	otherUID  = 64002
)

// statusAs runs `aztarn agent status` as uid/gid and returns its exit
// code and output.
func statusAs(t *testing.T, sock string, uid, gid uint32, asJSON bool) (int, string, string) {
	t.Helper()
	cmd := exec.Command(reachable(t), "-test.run=^$")
	cmd.Env = append(os.Environ(), statusClientEnv+"="+sock)
	if asJSON {
		cmd.Env = append(cmd.Env, statusClientJSON+"=1")
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uid, Gid: gid, NoSetGroups: true}}
	var out, errb strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0, out.String(), errb.String()
	case errors.As(err, &exit):
		return exit.ExitCode(), out.String(), errb.String()
	case errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.EPERM):
		t.Skip("switching user needs real root, not root of a single-user namespace")
	}
	t.Fatal(err)
	return 0, "", ""
}

// statusGroup picks a group that exists on the host for the socket.
func statusGroup(t *testing.T) (string, uint32) {
	t.Helper()
	for _, name := range []string{"nogroup", "daemon", "users", "adm"} {
		if g, err := user.LookupGroup(name); err == nil {
			gid, _ := strconv.Atoi(g.Gid)
			if gid != 0 {
				return name, uint32(gid)
			}
		}
	}
	t.Skip("no usable group on this host")
	return "", 0
}

// reachable copies this test binary to a directory that every user may
// enter: go test builds it in one that only its own user may.
func reachable(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("/proc/self/exe")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	os.Chmod(filepath.Dir(dir), 0o755)
	os.Chmod(dir, 0o755)
	p := filepath.Join(dir, "agent.test")
	if err := os.WriteFile(p, b, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// listenStatus serves status from a socket created like the agent's, in
// a directory every user may traverse.
func listenStatus(t *testing.T) (string, uint32) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	// t.TempDir's own parent is 0700: open both so every user reaches the
	// socket and only its mode and the peer check decide.
	dir := t.TempDir()
	os.Chmod(filepath.Dir(dir), 0o755)
	os.Chmod(dir, 0o755)
	group, gid := statusGroup(t)
	sock := filepath.Join(dir, "agent.sock")
	ln, g, err := status.Listen(sock, group)
	if errors.Is(err, syscall.EINVAL) {
		t.Skip("the group is not mapped in this user namespace; run as real root")
	}
	if err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(sock)
	if st.Mode().Perm() != status.SocketMode || st.Sys().(*syscall.Stat_t).Gid != gid || g != int(gid) {
		t.Fatalf("socket mode %v gid %d", st.Mode().Perm(), st.Sys().(*syscall.Stat_t).Gid)
	}
	srv := &status.Server{
		Authorize: status.PeerCheck(g),
		Handle: func(string) (any, error) {
			return &status.Snapshot{V: 1, Version: "test", Enrollment: "enrolled", Capture: []status.Interface{}, HEP: []status.HEP{}}, nil
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { srv.Serve(ctx, ln); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return sock, gid
}

// Root reads the status of a running agent, in the human view and as
// JSON.
//
// Requirements: 001/FR-025
func TestAgentStatusRoot(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root in a network namespace (unshare -rn)")
	}
	srv := enrolltest.New(t)
	agent := startAgent(t, srv, "lo", "")
	sock := agent.sock
	code, out, errOut := statusAs(t, sock, 0, 0, true)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	var s status.Snapshot
	if err := json.Unmarshal([]byte(out), &s); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if s.Enrollment != StateEnrolled || s.Connection.State != "connected" || s.NodeID == nil || len(s.Capture) != 1 || s.Capture[0].Interface != "lo" {
		t.Errorf("status %s", out)
	}
	code, out, _ = statusAs(t, sock, 0, 0, false)
	if code != 0 || !strings.Contains(out, "Connection: connected") || !strings.Contains(out, "Tables (used / cap)") {
		t.Errorf("human view (exit %d):\n%s", code, out)
	}
	// diag from the running agent carries no secret.
	b, err := status.Query(context.Background(), sock, status.CmdDiag)
	if err != nil {
		t.Fatal(err)
	}
	var d status.Diag
	if err := json.Unmarshal(b, &d); err != nil || len(d.Logs) == 0 || d.Capabilities.CapEff == nil {
		t.Errorf("diag %v: %.300s", err, b)
	}
	if strings.Contains(string(b), "PRIVATE KEY") || !strings.Contains(string(b), `"token":"(redacted)"`) {
		t.Error("diag carries a secret")
	}
}

// A member of status.group reads the status.
//
// Requirements: 001/FR-025
func TestAgentStatusGroup(t *testing.T) {
	sock, gid := listenStatus(t)
	if code, out, errOut := statusAs(t, sock, memberUID, gid, false); code != 0 || !strings.Contains(out, "Enrollment: enrolled") {
		t.Errorf("exit %d: %s %s", code, out, errOut)
	}
}

// Any other user is refused: exit 6 and AZ-1051, by the socket mode and,
// should the mode be wrong, by the peer check.
//
// Requirements: 001/FR-025
func TestAgentStatusOther(t *testing.T) {
	sock, _ := listenStatus(t)
	code, out, errOut := statusAs(t, sock, otherUID, otherUID, false)
	if code != cli.AgentExitDenied || !strings.HasPrefix(errOut, "AZ-1051") || out != "" {
		t.Errorf("by mode: exit %d: %q %q", code, out, errOut)
	}
	os.Chmod(sock, 0o666) // a misconfigured mode: SO_PEERCRED still refuses
	code, out, errOut = statusAs(t, sock, otherUID, otherUID, false)
	if code != cli.AgentExitDenied || !strings.HasPrefix(errOut, "AZ-1051") || out != "" {
		t.Errorf("by peer check: exit %d: %q %q", code, out, errOut)
	}
}
