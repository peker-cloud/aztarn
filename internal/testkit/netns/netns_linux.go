// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux

package netns

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// Run executes the calling test inside new user and network namespaces.
// In the parent it re-runs the test binary for this test only, reports the
// child's result and returns false. In the child it brings the loopback
// interface up and returns true, so the test body runs there.
func Run(t *testing.T) bool {
	t.Helper()
	if Inside() {
		if err := LoopbackUp(); err != nil {
			t.Fatalf("netns: bringing lo up: %v", err)
		}
		return true
	}
	args := []string{"-test.run", runPattern(t.Name()), "-test.count=1", "-test.v"}
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), EnvInside+"=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNET,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
	}
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		// The namespaces could not be created: try sudo -n.
		sudo := exec.Command("sudo", append([]string{"-n", "env", EnvInside + "=1", "unshare", "--net", "--", os.Args[0]}, args...)...)
		out, err = sudo.CombinedOutput()
		if err != nil && !errors.As(err, &exit) || exit != nil && sudoRefused(out) {
			t.Skip(SkipMessage(os.ReadFile))
		}
	}
	t.Logf("inside the namespace:\n%s", out)
	if err != nil {
		t.Fatalf("netns: the test failed inside the namespace: %v", err)
	}
	return false
}

func sudoRefused(out []byte) bool {
	s := string(out)
	return len(s) < 512 && (strings.Contains(s, "password is required") || strings.Contains(s, "not allowed") || strings.Contains(s, "sudo:"))
}

// LoopbackUp sets the IFF_UP flag on "lo".
func LoopbackUp() error {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	ifr, err := unix.NewIfreq("lo")
	if err != nil {
		return err
	}
	if err := unix.IoctlIfreq(fd, unix.SIOCGIFFLAGS, ifr); err != nil {
		return err
	}
	ifr.SetUint16(ifr.Uint16() | unix.IFF_UP)
	return unix.IoctlIfreq(fd, unix.SIOCSIFFLAGS, ifr)
}
