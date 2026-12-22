// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package privs

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Report says what Drop did, for the diagnostic bundle.
type Report struct {
	UserSwitched    bool
	UID, GID        int
	BoundingReduced bool // false when the bounding set could not be reduced (no CAP_SETPCAP)
}

// allThreads runs a system call on every thread of the process:
// capabilities, keep-caps and no_new_privs are per thread on Linux.
func allThreads(trap, a1, a2, a3 uintptr) error {
	if _, _, e := syscall.AllThreadsSyscall(trap, a1, a2, a3); e != 0 {
		return e
	}
	return nil
}

func prctl(option, arg2 uintptr) error {
	return allThreads(unix.SYS_PRCTL, option, arg2, 0)
}

// lastCap returns the highest capability the kernel knows.
func lastCap() int {
	b, err := os.ReadFile("/proc/sys/kernel/cap_last_cap")
	if err != nil {
		return unix.CAP_LAST_CAP
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return unix.CAP_LAST_CAP
	}
	return n
}

// Drop reduces the process to CAP_NET_RAW (R-13). It runs right after the
// packet sockets are open:
//
//  1. the bounding set keeps only CAP_NET_RAW (when CAP_SETPCAP allows);
//  2. started as root, the process switches to runAs, keeping its
//     permitted set through PR_SET_KEEPCAPS;
//  3. permitted and effective become CAP_NET_RAW, inheritable and ambient
//     are cleared;
//  4. PR_SET_NO_NEW_PRIVS is set.
//
// CAP_NET_RAW stays so a ring can be re-opened after an interface is
// removed and recreated. Without CAP_NET_RAW in the permitted set the
// result is AZ-1004.
func Drop(runAs string) (*Report, error) {
	rep := &Report{UID: os.Getuid(), GID: os.Getgid(), BoundingReduced: true}
	for c := 0; c <= lastCap(); c++ {
		if c == unix.CAP_NET_RAW {
			continue
		}
		err := prctl(unix.PR_CAPBSET_DROP, uintptr(c))
		if errors.Is(err, unix.EPERM) {
			rep.BoundingReduced = false
			break
		}
		if err != nil && !errors.Is(err, unix.EINVAL) {
			return rep, fmt.Errorf("privs: bounding set: %w", err)
		}
	}
	if os.Geteuid() == 0 && runAs != "" && runAs != "root" {
		u, err := user.Lookup(runAs)
		if err != nil {
			return rep, fmt.Errorf("privs: user %s: %w", runAs, err)
		}
		uid, _ := strconv.Atoi(u.Uid)
		gid, _ := strconv.Atoi(u.Gid)
		if err := prctl(unix.PR_SET_KEEPCAPS, 1); err != nil {
			return rep, fmt.Errorf("privs: keep caps: %w", err)
		}
		if err := syscall.Setgroups(nil); err != nil {
			return rep, fmt.Errorf("privs: groups: %w", err)
		}
		if err := syscall.Setgid(gid); err != nil {
			return rep, fmt.Errorf("privs: gid %d: %w", gid, err)
		}
		if err := syscall.Setuid(uid); err != nil {
			return rep, fmt.Errorf("privs: uid %d: %w", uid, err)
		}
		if err := prctl(unix.PR_SET_KEEPCAPS, 0); err != nil {
			return rep, fmt.Errorf("privs: keep caps: %w", err)
		}
		rep.UserSwitched, rep.UID, rep.GID = true, uid, gid
	}
	hdr := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var data [2]unix.CapUserData
	data[0].Permitted = 1 << unix.CAP_NET_RAW
	data[0].Effective = 1 << unix.CAP_NET_RAW
	if err := allThreads(unix.SYS_CAPSET, uintptr(unsafe.Pointer(&hdr)), uintptr(unsafe.Pointer(&data[0])), 0); err != nil {
		if errors.Is(err, unix.EPERM) {
			return rep, errcode.Wrap(errcode.AgentNoCapNetRaw, err)
		}
		return rep, fmt.Errorf("privs: capset: %w", err)
	}
	if err := allThreads(unix.SYS_PRCTL, unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_CLEAR_ALL, 0); err != nil && !errors.Is(err, unix.EINVAL) {
		return rep, fmt.Errorf("privs: ambient: %w", err)
	}
	if err := prctl(unix.PR_SET_NO_NEW_PRIVS, 1); err != nil {
		return rep, fmt.Errorf("privs: no_new_privs: %w", err)
	}
	return rep, nil
}
