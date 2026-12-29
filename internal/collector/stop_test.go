// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector_test

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/chain"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

// The end of a stream that a stop cuts is in the record before it is closed:
// its file is complete, and the chain ends with it.
//
// Requirements: 004/FR-030, 008/FR-013
func TestRecordOfTheLastStream(t *testing.T) {
	_ = t.TempDir() // is deleted after what follows
	dir := ""
	t.Cleanup(func() {
		files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
		if len(files) != 1 {
			t.Fatalf("%q", files)
		}
		b, err := os.ReadFile(files[0])
		if err != nil {
			t.Fatal(err)
		}
		lines := bytes.Split(bytes.TrimSpace(b), []byte("\n"))
		last := lines[len(lines)-1]
		if !bytes.Contains(last, []byte(accesslog.LiveEnd)) {
			t.Errorf("the last record is %s", last)
		}
		if end, ok := chain.End(dir); !ok || end != chain.Of(last) {
			t.Error("the chain does not end with the last record")
		}
	})
	r := webrig.Start(t, "")
	dir = filepath.Join(r.Config().State.Dir, accesslog.Dir)
	_, secret := r.Token("reader", nil)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, r.URL+"/api/v1/live/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		t.Fatal(res.StatusCode)
	}
}
