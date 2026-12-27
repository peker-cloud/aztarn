// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// Every SIP status from 400 to 699 has the color, and nothing else.
//
// Requirements: 005/FR-006
func TestErrorCodesHaveAColor(t *testing.T) {
	s := withCalls(t, anyRange)
	_, secret := s.Token("person", nil)
	cookie := s.signIn(secret, false)
	const marked = `<span class="error-code">`
	to := s.Clock.Now().UTC().Truncate(time.Second)
	from := to.Add(-399 * 24 * time.Hour).Format(time.RFC3339)
	// One golden call has a 487 and was answered: it shows no code.
	for _, code := range []string{"486", "487", "200"} {
		x := s.see(find("code:"+code, "from", from, "to", to.Format(time.RFC3339)), cookie)
		ids, cells := x.rows()
		want := 0
		for _, row := range cells {
			if code != "200" && row[3] == code {
				want++
			}
		}
		if x.status != http.StatusOK || len(ids) == 0 || (want > 0) != (code != "200") || strings.Count(x.body, marked) != want || strings.Count(x.body, marked+code+"</span>") != want {
			t.Errorf("%s: %d, %d calls, %d with the color", code, x.status, len(ids), strings.Count(x.body, marked))
		}
	}
	for name, want := range map[string]int{"basic-call": 0, "busy": 1} {
		x := s.see("/calls/"+s.Calls[name][0].String(), cookie)
		if got := strings.Count(x.body, marked); got != want {
			t.Errorf("%s: %d messages with the color, want %d", name, got, want)
		}
		if got := strings.Contains(x.body, `data-value="outcome" class="error-code"`); got != (want > 0) {
			t.Errorf("%s: the outcome has the color: %t", name, got)
		}
	}
}
