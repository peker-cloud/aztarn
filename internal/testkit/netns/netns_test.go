// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package netns

import (
	"errors"
	"regexp"
	"strings"
	"testing"
)

// Requirements: 012/FR-001
func TestSkipMessageNamesTheSysctl(t *testing.T) {
	files := map[string]string{
		"/proc/sys/kernel/unprivileged_userns_clone":             "0\n",
		"/proc/sys/kernel/apparmor_restrict_unprivileged_userns": "1\n",
		"/proc/sys/user/max_user_namespaces":                     "63000\n",
	}
	read := func(p string) ([]byte, error) {
		if s, ok := files[p]; ok {
			return []byte(s), nil
		}
		return nil, errors.New("missing")
	}
	msg := SkipMessage(read)
	for _, want := range []string{"sudo sysctl -w kernel.unprivileged_userns_clone=1", "sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0", "docs/en/testing/prerequisites.md"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message lacks %q: %s", want, msg)
		}
	}
	if strings.Contains(msg, "max_user_namespaces") {
		t.Errorf("message names a setting that is not the cause: %s", msg)
	}
	none := SkipMessage(func(string) ([]byte, error) { return nil, errors.New("x") })
	if !strings.Contains(none, "enable user namespaces") {
		t.Errorf("generic message: %s", none)
	}
}

func TestRunPatternSelectsExactlyOneTest(t *testing.T) {
	re := regexp.MustCompile(strings.Split(runPattern("TestA.b+c"), "/")[0])
	if !re.MatchString("TestA.b+c") || re.MatchString("TestA.b+cd") || re.MatchString("TestAxbbc") {
		t.Errorf("pattern %q", runPattern("TestA.b+c"))
	}
	if got := runPattern("TestX/sub_case"); got != "^TestX$/^sub_case$" {
		t.Errorf("subtest pattern %q", got)
	}
}
