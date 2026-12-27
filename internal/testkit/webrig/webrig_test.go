// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package webrig

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/peker-cloud/aztarn/internal/api"
)

// The rig finds every golden call through the API.
//
// Requirements: 012/FR-001
func TestGoldenCallsAreThere(t *testing.T) {
	r := Start(t, "../../../testdata/golden")
	_, secret := r.Token("test", nil)
	n := 0
	for name, calls := range r.Calls {
		for _, id := range calls {
			n++
			req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, r.URL+api.Base+"/calls/"+id.String()+"?raw=false", nil)
			req.Header.Set("Authorization", "Bearer "+secret)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			var d api.CallHead
			err = json.NewDecoder(resp.Body).Decode(&d)
			resp.Body.Close()
			if err != nil || resp.StatusCode != http.StatusOK || d.State != "stored" || d.DetailState != "found" {
				t.Fatalf("%s: %d %v %+v", name, resp.StatusCode, err, d)
			}
			// As a person reads, below the rate of the API.
			if n%50 == 0 {
				r.Clock.Forward(10e9)
			}
		}
	}
	if n < 20 {
		t.Errorf("only %d calls", n)
	}
}
