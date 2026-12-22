// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux

package status

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/user"
	"slices"
	"strconv"

	"golang.org/x/sys/unix"
)

// SocketMode is the mode of the status socket (R-17).
const SocketMode = 0o660

// Listen creates the status socket at path with mode 0660 and group
// group, replacing a stale socket left by a previous run. The group's ID
// is returned for PeerCheck; -1 when the group does not exist (only root
// is then allowed).
func Listen(path, group string) (net.Listener, int, error) {
	if st, err := os.Lstat(path); err == nil && st.Mode()&os.ModeSocket != 0 {
		os.Remove(path)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, -1, err
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(true)
	gid := -1
	if g, err := user.LookupGroup(group); err == nil {
		gid, _ = strconv.Atoi(g.Gid)
	}
	if gid >= 0 {
		if err := os.Chown(path, -1, gid); err != nil {
			ln.Close()
			return nil, -1, fmt.Errorf("status socket group %s: %w", group, err)
		}
	}
	if err := os.Chmod(path, SocketMode); err != nil {
		ln.Close()
		return nil, -1, err
	}
	return ln, gid, nil
}

// ErrPeer is a peer that is neither root nor in the status group.
var ErrPeer = errors.New("status: peer not allowed")

// PeerCheck returns an Authorize function: the peer's UID must be 0, its
// GID gid, or the peer's user a member of gid. The socket mode already
// enforces this; the check guards against a misconfigured directory.
func PeerCheck(gid int) func(net.Conn) error {
	return func(c net.Conn) error {
		uc, ok := c.(*net.UnixConn)
		if !ok {
			return ErrPeer
		}
		raw, err := uc.SyscallConn()
		if err != nil {
			return err
		}
		var cred *unix.Ucred
		var cerr error
		if err := raw.Control(func(fd uintptr) {
			cred, cerr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		}); err != nil {
			return err
		}
		if cerr != nil {
			return cerr
		}
		if Allowed(cred.Uid, cred.Gid, gid, groupsOf) {
			return nil
		}
		return ErrPeer
	}
}

// Allowed is the peer rule: UID 0, primary group gid, or member of gid.
func Allowed(uid, primary uint32, gid int, groups func(uid uint32) []string) bool {
	if uid == 0 {
		return true
	}
	if gid < 0 {
		return false
	}
	if int(primary) == gid {
		return true
	}
	return slices.Contains(groups(uid), strconv.Itoa(gid))
}

func groupsOf(uid uint32) []string {
	u, err := user.LookupId(strconv.FormatUint(uint64(uid), 10))
	if err != nil {
		return nil
	}
	ids, _ := u.GroupIds()
	return ids
}
