// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package build

import (
	"runtime/debug"
	"testing"
	"time"
)

// Requirements: 005/FR-017, 005/FR-017a
func TestInfo(t *testing.T) {
	got := of([]debug.BuildSetting{{Key: "GOOS", Value: "linux"}, {Key: "vcs.revision", Value: "abc"}, {Key: "vcs.time", Value: "2026-12-01T10:00:00Z"}, {Key: "vcs.modified", Value: "true"}})
	if want := (Info{"abc", time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), true}); got != want {
		t.Errorf("%+v, want %+v", got, want)
	}
	if got := of(nil); got != (Info{}) {
		t.Errorf("without a repository: %+v", got)
	}
	for _, x := range []struct{ commit, configured, version, want string }{
		{"abc", "https://git.example.com/aztarn", "v1.2.3", "https://git.example.com/aztarn"},
		{"abc", Repository, "v1.2.3", Repository + "/tree/v1.2.3"},
		{"abc", Repository, "v1.2.3-rc.1", Repository + "/tree/v1.2.3-rc.1"},
		{"abc", Repository, "dev", Repository + "/tree/abc"},
		{"abc", "", "v0.0.0-20261201100000-abc", Repository + "/tree/abc"},
		{"", Repository, "dev", Repository},
	} {
		if got := (Info{Commit: x.commit}).SourceURL(x.configured, x.version); got != x.want {
			t.Errorf("%+v: %s", x, got)
		}
	}
}
