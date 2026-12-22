// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
)

// chownIdentity gives the identity directory and its files to the service
// user when enrollment ran as root, so renewal can rewrite them after the
// agent drops to that user (R-12, R-13).
func chownIdentity(dir, runAs string) error {
	if os.Geteuid() != 0 || runAs == "" || runAs == "root" {
		return nil
	}
	u, err := user.Lookup(runAs)
	var unknown user.UnknownUserError
	if errors.As(err, &unknown) {
		// No service user on this host (a manual run): the identity stays
		// with the current user, and run.user is checked when the agent
		// starts.
		return nil
	}
	if err != nil {
		return err
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	return filepath.WalkDir(dir, func(p string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Lchown(p, uid, gid)
	})
}
