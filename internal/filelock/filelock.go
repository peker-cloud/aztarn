// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package filelock coordinates processes that share a directory: the
// collector and the commands that an operator runs beside it.
package filelock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// ErrHeld tells that another process has the lock.
var ErrHeld = errors.New("held by another process")

// Try takes the lock of the file at path, which is created when it is
// missing, without waiting. Closing the file releases the lock, and so does
// the end of the process. The error is ErrHeld when another holder has it,
// also one in this process.
func Try(path string) (*os.File, error) {
	_, serr := os.Lstat(path)
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if serr != nil {
		err = MatchOwner(path)
	}
	ok := false
	if err == nil {
		ok, err = lockFile(f)
	}
	if err == nil && !ok {
		err = fmt.Errorf("%s: %w", filepath.Base(path), ErrHeld)
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// Wait is Try, repeated for at most the given time.
func Wait(ctx context.Context, path string, limit time.Duration) (*os.File, error) {
	end := time.Now().Add(limit)
	for pause := 2 * time.Millisecond; ; pause = min(2*pause, 10*time.Millisecond) { // short: the lock may be free only for moments
		f, err := Try(path)
		if !errors.Is(err, ErrHeld) || time.Now().After(end) {
			return f, err
		}
		select {
		case <-time.After(pause):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}
