// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux

package admin

import (
	"errors"
	"net"
	"os/user"
	"strconv"

	"golang.org/x/sys/unix"

	"github.com/peker-cloud/aztarn/internal/agent/status"
)

// Listen creates the admin socket with mode 0660 and group group (the
// agent status socket's rules, 001 R-17), and returns its group ID for
// the peer check (-1 when the group does not exist: root only).
func Listen(path, group string) (net.Listener, error) {
	ln, gid, err := status.Listen(path, group)
	if err != nil {
		return nil, err
	}
	adminGID = gid
	return ln, nil
}

var adminGID = -1

// peerOf reads the peer's credentials with SO_PEERCRED.
func peerOf(c net.Conn) (Peer, error) {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return Peer{}, errors.New("admin: not a Unix socket")
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return Peer{}, err
	}
	var cred *unix.Ucred
	var cerr error
	if err := raw.Control(func(fd uintptr) {
		cred, cerr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return Peer{}, err
	}
	if cerr != nil {
		return Peer{}, cerr
	}
	p := Peer{UID: cred.Uid, User: strconv.FormatUint(uint64(cred.Uid), 10), Root: cred.Uid == 0}
	if u, err := user.LookupId(p.User); err == nil {
		p.User = u.Username
	}
	p.Group = status.Allowed(cred.Uid, cred.Gid, adminGID, groupsOf)
	return p, nil
}

func groupsOf(uid uint32) []string {
	u, err := user.LookupId(strconv.FormatUint(uint64(uid), 10))
	if err != nil {
		return nil
	}
	ids, _ := u.GroupIds()
	return ids
}
