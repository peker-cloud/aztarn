// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/testkit/openapi"
)

// asker asks a running collector with a new token.
func asker(t *testing.T, rt *Runtime) func(method, path string, status int, into any) {
	return askerAs(t, rt, access.NewToken{Name: "test", Permissions: access.Permissions})
}

// askerAs asks with a token that may have limits.
func askerAs(t *testing.T, rt *Runtime, as access.NewToken) func(method, path string, status int, into any) {
	t.Helper()
	as.By = state.Actor{User: "root"}
	_, token, err := rt.APITokens.Create(as, nil)
	if err != nil {
		t.Fatal(err)
	}
	document, err := openapi.Parse(api.Document())
	if err != nil {
		t.Fatal(err)
	}
	return func(method, path string, status int, into any) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, "http://"+rt.API.Addr().String()+api.Base+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != status {
			t.Fatalf("%s: %v %d, want %d\n%s", path, err, resp.StatusCode, status, b)
		}
		if err := document.Check(method, path, status, b); err != nil {
			t.Error(err)
		}
		if err := json.Unmarshal(b, into); err != nil {
			t.Fatalf("%s: %v\n%s", path, err, b)
		}
	}
}

// Requirements: 004/FR-010, 004/FR-027, 004/FR-030, 004/FR-032
func TestAPIOfARunningCollector(t *testing.T) {
	t.Parallel()
	cfg, path := standaloneConfig(t, filepath.Join(t.TempDir(), "data"))
	rt, logs, stop := serve(t, cfg, path)
	ask := asker(t, rt)
	busyCall(t, rt, "api@example.com")
	var found api.Calls
	eventually(t, "the call is found", func() bool {
		ask("GET", "/calls?q=code:486", 200, &found)
		return len(found.Calls) == 1
	})
	var call api.CallDetail
	// It is in the write queue until the batch that has it is complete.
	eventually(t, "the call is stored", func() bool {
		ask("GET", "/calls/"+found.Calls[0].CallUUID, 200, &call)
		return call.State == "stored"
	})
	if len(call.Messages) == 0 || call.Messages[0].Observations[0].Raw == nil {
		t.Errorf("%+v", call)
	}
	var st Status
	ask("GET", "/collector/status", 200, &st)
	if st.API == nil || st.API.Tokens != 1 || st.API.Encrypted || st.API.Listen != rt.API.Addr().String() || st.API.Connections == 0 || st.Storage.Backend != config.BackendSQLite {
		t.Errorf("%+v", st)
	}
	if out := RenderStatus(i18n.For("en"), &st); !strings.Contains(out, "API: "+st.API.Listen) {
		t.Errorf("%s", out)
	}
	if _, err := rt.Reload(); err != nil {
		t.Fatal(err)
	}
	ask("GET", "/calls", 200, &found)
	addr := rt.API.Addr().String()
	stop()
	if c, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		_ = c.Close()
		t.Error("the API is open after the stop")
	}
	if l := logs.String(); !strings.Contains(l, `"api":"`+addr+`"`) || strings.Contains(l, `"level":"ERROR"`) {
		t.Errorf("log:\n%s", l)
	}
	files, err := filepath.Glob(filepath.Join(cfg.State.Dir, "access", "*.jsonl"))
	if err != nil || len(files) != 1 {
		t.Fatalf("access record: %v %v", files, err)
	}
	b, err := os.ReadFile(files[0])
	if err != nil || strings.Count(string(b), `"action":"search"`) < 2 || !strings.Contains(string(b), `"action":"call.read_raw"`) {
		t.Errorf("access record: %v\n%s", err, b)
	}
}

// Requirements: 004/FR-010, 004/FR-032
func TestAPIWithoutDatabaseAndTurnedOff(t *testing.T) {
	t.Parallel()
	cfg, path := testConfig(t, "")
	rt, _, stop := serve(t, cfg, path)
	var e api.Error
	ask := asker(t, rt)
	ask("GET", "/calls", 503, &e)
	if e.Error.Code != "AZ-1325" {
		t.Errorf("%+v", e)
	}
	var st Status
	ask("GET", "/collector/status", 200, &st)
	stop()

	cfg, path = testConfig(t, "")
	cfg.API.Enabled = false
	rt, _, stop = serve(t, cfg, path)
	if rt.API != nil || rt.StatusView().API != nil {
		t.Error("the API is open with api.enabled false")
	}
	stop()
}
