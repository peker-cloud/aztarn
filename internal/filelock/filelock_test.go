// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package filelock

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Requirements: 003/FR-033
func TestLock(t *testing.T) {
	p := filepath.Join(t.TempDir(), "lock")
	f, err := Try(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Try(p); !errors.Is(err, ErrHeld) {
		t.Errorf("second holder: %v", err)
	}
	if _, err := Wait(t.Context(), p, 20*time.Millisecond); !errors.Is(err, ErrHeld) {
		t.Errorf("wait: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Wait(ctx, p, time.Minute); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled wait: %v", err)
	}
	time.AfterFunc(30*time.Millisecond, func() { _ = f.Close() })
	g, err := Wait(t.Context(), p, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	_ = g.Close()
	if _, err := Try(filepath.Join(p, "x")); err == nil || errors.Is(err, ErrHeld) {
		t.Errorf("no directory: %v", err)
	}
	if st, err := os.Stat(p); err != nil || os.PathSeparator == '/' && st.Mode().Perm() != 0o600 {
		t.Errorf("%v %v", st.Mode(), err)
	}
}
