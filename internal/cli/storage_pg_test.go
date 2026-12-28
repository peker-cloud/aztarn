// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build storage

package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/contracttest"
	"github.com/peker-cloud/aztarn/internal/storage/postgres"
	"github.com/peker-cloud/aztarn/internal/testkit/pg"
	"github.com/peker-cloud/aztarn/internal/testkit/s3"
)

func TestMain(m *testing.M) { pg.Main(m) }

// storageConfig writes a configuration that uses db. The credentials are
// in variables.
func storageConfig(t *testing.T, db pg.Roles, maintenance bool) string {
	t.Helper()
	t.Setenv("AZTARN_TEST_WRITER", db.Writer)
	t.Setenv("AZTARN_TEST_READER", db.Reader)
	t.Setenv("AZTARN_TEST_MAINTENANCE", db.Maintenance)
	m := ""
	if maintenance {
		m = "    maintenance: {dsn_env: AZTARN_TEST_MAINTENANCE}\n"
	}
	path := filepath.Join(t.TempDir(), "collector.yaml")
	y := fmt.Sprintf("storage:\n  postgres:\n    writer: {dsn_env: AZTARN_TEST_WRITER}\n    reader: {dsn_env: AZTARN_TEST_READER}\n%s    roles: {writer: %s, reader: %s}\n  disk: {max_bytes: 1GiB}\n", m, db.WriterRole, db.ReaderRole)
	if err := os.WriteFile(path, []byte(y), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func openStore(t *testing.T, db pg.Roles) *postgres.Store {
	t.Helper()
	s, err := postgres.Open(t.Context(), postgres.Options{
		DSN: func(r postgres.Role) (string, error) {
			return map[postgres.Role]string{postgres.RoleWriter: db.Writer, postgres.RoleReader: db.Reader, postgres.RoleMaintenance: db.Maintenance}[r], nil
		},
		WriterRole: db.WriterRole, ReaderRole: db.ReaderRole,
	}, postgres.StartOptions{Maintain: true, Days: []storage.Date{storage.DateOf(time.Now())}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func admin1(t *testing.T, db pg.Roles, sql string) {
	t.Helper()
	c, err := pgx.Connect(t.Context(), db.Admin)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(t.Context())
	if _, err := c.Exec(t.Context(), sql); err != nil {
		t.Fatal(err)
	}
}

// Requirements: 003/FR-007, 003/FR-031, 003/FR-032
func TestStorageCheckCommand(t *testing.T) {
	db := pg.NewRoles(t)
	cfg := storageConfig(t, db, true)
	check := func(want int, args ...string) (string, StorageCheck) {
		t.Helper()
		args = append([]string{"storage", "check", "--config", cfg}, args...)
		code, text, errOut := run(t, "en", args...)
		if code != want {
			t.Errorf("%v: exit %d, want %d\n%s%s", args, code, want, text, errOut)
		}
		_, js, _ := run(t, "en", append(args, "--json")...)
		var c StorageCheck
		if err := json.Unmarshal([]byte(js), &c); err != nil {
			t.Fatalf("%v: %s", err, js)
		}
		if c.OK != (want == ExitOK) {
			t.Errorf("ok is %v", c.OK)
		}
		return text, c
	}
	if text, c := check(CollectorExitRuntime); !strings.Contains(text, fmt.Sprintf("Migrations not applied yet: %d", postgres.KnownSchema())) || c.Roles[0].Schema != 0 {
		t.Errorf("empty database:\n%s", text)
	}
	// It takes no lock: a collector may be running.
	openStore(t, db)
	text, c := check(ExitOK)
	if len(c.Roles) != 3 || c.Backend != "postgres" || c.Disk.Bytes == nil || c.Disk.MaxBytes != 1<<30 || !strings.Contains(text, "Every check passed.") {
		t.Errorf("%+v\n%s", c, text)
	}
	admin1(t, db, "GRANT DELETE ON calls.call TO "+db.WriterRole)
	if text, _ := check(CollectorExitRuntime); !strings.Contains(text, "can DELETE on calls.call") {
		t.Errorf("wrong rights:\n%s", text)
	}
	admin1(t, db, "REVOKE DELETE ON calls.call FROM "+db.WriterRole)

	cfg = storageConfig(t, db, false)
	if text, c := check(ExitOK); len(c.Roles) != 2 || !strings.Contains(text, "Role maintenance: not configured") {
		t.Errorf("without maintenance:\n%s", text)
	}
	file := filepath.Join(t.TempDir(), "dsn")
	if err := os.WriteFile(file, []byte(db.Maintenance), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, c := check(ExitOK, "--maintenance-dsn-file", file); len(c.Roles) != 3 {
		t.Errorf("with a credential file: %+v", c)
	}
	t.Setenv("AZTARN_TEST_READER", "postgres://nobody:do-not-print-me@127.0.0.1:1/x?sslmode=disable")
	if text, _ := check(CollectorExitRuntime); !strings.Contains(text, "Role reader: not connected") || strings.Contains(text, "do-not-print-me") {
		t.Errorf("reader down:\n%s", text)
	}
	if code, _, _ := run(t, "en", "storage", "check", "--config", filepath.Join(t.TempDir(), "none.yaml")); code != CollectorExitConfig {
		t.Errorf("missing configuration: %d", code)
	}
}

// Requirements: 003/FR-025
func TestStorageCallCommand(t *testing.T) {
	db := pg.NewRoles(t)
	cfg := storageConfig(t, db, false)
	s := openStore(t, db)
	enc, err := calldetail.NewEncoder()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Millisecond)
	hop := func(ms int, raw string) *callv1.Hop {
		return &callv1.Hop{Observations: []*callv1.Observation{{
			NodeId: "edge-a", CorrectedNs: now.Add(time.Duration(ms) * time.Millisecond).UnixNano(), Raw: []byte(raw),
			Src: &agentv1.Endpoint{Ip: []byte{192, 0, 2, 10}, Port: 5060}, Dst: &agentv1.Endpoint{Ip: []byte{198, 51, 100, 20}, Port: 5060},
		}}}
	}
	id := writeq.UUID{0xab, 1}
	d, err := enc.Detail(&callv1.CallDetail{Schema: callv1.Schema_SCHEMA_V1, Hops: []*callv1.Hop{hop(0, "INVITE sip:5550002@example.org SIP/2.0\r\n\r\n"), hop(20, "SIP/2.0 200 OK\r\n\r\n")}})
	if err != nil {
		t.Fatal(err)
	}
	l, err := enc.Late(&callv1.LateAddition{Schema: callv1.Schema_SCHEMA_V1, Hops: []*callv1.Hop{hop(5, "SIP/2.0 180 Ringing\r\n\r\n")}})
	if err != nil {
		t.Fatal(err)
	}
	day := storage.DateOf(now)
	call := func(id writeq.UUID, block []byte) *writeq.CallRecord {
		return &writeq.CallRecord{UUID: id, Day: day, CallID: "c1@example.com", CloseReason: "bye", FirstAt: now, LastAt: now, Caller: new("5550001"), SetupMS: new(int64(20)), Nodes: []string{"edge-a"}, Detail: block, DetailDictID: d.DictID}
	}
	damaged := writeq.UUID{0xab, 2}
	if err := s.Write(t.Context(), []writeq.Record{
		call(id, d.Data), call(damaged, []byte("damaged")),
		&writeq.LateAddition{UUID: writeq.UUID{9}, CallUUID: id, Day: day, Detail: l.Data, DetailDictID: l.DictID},
	}); err != nil {
		t.Fatal(err)
	}
	const ends = "192.0.2.10:5060 -> 198.51.100.20:5060  "
	code, out, errOut := run(t, "en", "storage", "call", id.String(), "--config", cfg)
	for _, w := range []string{
		"call " + id.String(), "Caller: 5550001, callee: -", "Setup time: 20ms, duration: -",
		"         0  " + ends + "INVITE sip:5550002@example.org\n      5000  " + ends + "180 Ringing [late]\n     20000  " + ends + "200 OK\n",
	} {
		if code != ExitOK || !strings.Contains(out, w) {
			t.Errorf("exit %d, %q missing in\n%s%s", code, w, out, errOut)
		}
	}
	_, out, _ = run(t, "en", "storage", "call", strings.ReplaceAll(id.String(), "-", ""), "--json", "--config", cfg)
	var v struct {
		State string
		Call  struct {
			UUID string  `json:"call_uuid"`
			ID   string  `json:"call_id"`
			Day  string  `json:"day"`
			Name *string `json:"callee"`
		}
		Hops []StoredHop
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil || v.State != "found" || v.Call.UUID != id.String() || v.Call.Day != day.String() || v.Call.Name != nil || len(v.Hops) != 3 || !v.Hops[1].Late || v.Hops[2].AtUS != 20000 {
		t.Errorf("%v\n%s", err, out)
	}
	if strings.Contains(out, `"detail"`) {
		t.Errorf("the block is in the JSON: %s", out)
	}
	if code, out, _ := run(t, "es", "storage", "call", damaged.String(), "--config", cfg); code != ExitOK || !strings.Contains(out, "AZ-1220") || strings.Contains(out, "%!") {
		t.Errorf("damaged detail: %d\n%s", code, out)
	}
	if code, _, errOut := run(t, "en", "storage", "call", writeq.UUID{7}.String(), "--config", cfg); code != StorageExitNotFound || !strings.Contains(errOut, "No stored call") {
		t.Errorf("unknown call: %d %s", code, errOut)
	}
	t.Setenv("AZTARN_TEST_READER", "postgres://nobody@127.0.0.1:1/x?sslmode=disable")
	if code, _, errOut := run(t, "en", "storage", "call", id.String(), "--config", cfg); code != CollectorExitRuntime || !strings.Contains(errOut, "AZ-1201") {
		t.Errorf("database down: %d %s", code, errOut)
	}
}

// Requirements: 003/FR-014, 003/FR-015, 003/FR-037
func TestStorageMaintainCommand(t *testing.T) {
	db := pg.NewRoles(t)
	cfg := storageConfig(t, db, true)
	code, out, errOut := run(t, "en", "storage", "maintain", "--config", cfg)
	today := storage.DateOf(time.Now())
	if code != ExitOK || !strings.Contains(out, "Migrations applied.") || !strings.Contains(out, "Prepared: "+today.Add(7).String()) {
		t.Fatalf("first run: exit %d\n%s%s", code, out, errOut)
	}
	if code, out, _ := run(t, "en", "storage", "maintain", "--config", cfg); code != ExitOK || out != "Nothing was due.\n" {
		t.Errorf("second run: exit %d\n%s", code, out)
	}
	// Another run is in progress.
	m, err := postgres.OpenMaintenance(t.Context(), postgres.Options{DSN: func(postgres.Role) (string, error) { return db.Maintenance, nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	release, ok, err := m.Lock(t.Context())
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if code, _, errOut := run(t, "en", "storage", "maintain", "--config", cfg); code != StorageExitRunning || !strings.Contains(errOut, "in progress") {
		t.Errorf("two runs: exit %d %s", code, errOut)
	}
	release()

	old, gone := today.Add(-20), today.Add(-50)
	if err := m.Prepare(t.Context(), old, gone); err != nil {
		t.Fatal(err)
	}
	// A step that fails is named, and the others are done.
	admin1(t, db, "CREATE VIEW public.uses_a_day AS SELECT day FROM calls.call_"+strings.ReplaceAll(gone.String(), "-", ""))
	code, out, errOut = run(t, "en", "storage", "maintain", "--config", cfg)
	if code != CollectorExitRuntime || !strings.Contains(out, "AZ-1212: the maintenance step drop call failed for day "+gone.String()) || !strings.Contains(errOut, "AZ-1212") ||
		!strings.Contains(out, "Dropped: detail of "+old.String()) || !strings.Contains(out, "Frozen: call of "+old.String()+", 0 rows") || !strings.Contains(errOut, `"msg":"storage day dropped","type":"detail"`) {
		t.Errorf("exit %d\n%s%s", code, out, errOut)
	}

	code, out, errOut = run(t, "en", "storage", "days", "--config", cfg)
	if code != ExitOK || !strings.Contains(out, old.String()+"  call           frozen") || !strings.Contains(out, today.String()+"  detail         open") || !strings.Contains(out, "by type: 8") {
		t.Errorf("days: exit %d\n%s%s", code, out, errOut)
	}
	_, out, _ = run(t, "en", "storage", "days", "--json", "--config", cfg)
	var days []StorageDayView
	if err := json.Unmarshal([]byte(out), &days); err != nil || len(days) != 10*len(storage.DayTypes) || days[0].Day != gone.String() {
		t.Fatalf("%v: %d days\n%s", err, len(days), out)
	}
	for _, d := range days {
		if d.Bytes == nil || d.Day != gone.String() && (d.State == storage.DayFrozen) != (d.Rows != nil) || (d.State == storage.DayDropped) != (d.DroppedAt != nil) {
			t.Errorf("%+v", d)
		}
	}

	cfg = storageConfig(t, db, false)
	if code, _, errOut := run(t, "en", "storage", "maintain", "--config", cfg); code != CollectorExitConfig || !strings.Contains(errOut, "storage.postgres.maintenance") {
		t.Errorf("without a credential: exit %d %s", code, errOut)
	}
	file := filepath.Join(t.TempDir(), "dsn")
	if err := os.WriteFile(file, []byte("postgres://nobody:do-not-print-me@127.0.0.1:1/x?sslmode=disable"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := run(t, "en", "storage", "maintain", "--maintenance-dsn-file", file, "--config", cfg); code != CollectorExitRuntime || !strings.Contains(errOut, "AZ-1201") || strings.Contains(errOut, "do-not-print-me") {
		t.Errorf("database down: exit %d %s", code, errOut)
	}
	t.Setenv("AZTARN_TEST_READER", "postgres://nobody@127.0.0.1:1/x?sslmode=disable")
	if code, _, errOut := run(t, "en", "storage", "days", "--config", cfg); code != CollectorExitRuntime || !strings.Contains(errOut, "AZ-1201") {
		t.Errorf("days with the database down: exit %d %s", code, errOut)
	}
}

// The service has no maintenance credential; backup and restore receive it.
//
// Requirements: 003/FR-023, 003/FR-037
func TestBackupRestorePostgres(t *testing.T) {
	answer(t, "", "")
	dir := t.TempDir()
	host := func(db pg.Roles, name string) (conf, dsn string) {
		conf, dsn = storageConfig(t, db, false), filepath.Join(dir, name)
		b, err := os.ReadFile(conf)
		if err != nil {
			t.Fatal(err)
		}
		put(t, conf, string(b)+"state: {dir: "+filepath.ToSlash(filepath.Dir(conf))+"/state}\n")
		put(t, dsn, db.Maintenance)
		return conf, dsn
	}
	from, to := pg.NewRoles(t), pg.NewRoles(t)
	conf, dsn := host(from, "from")
	openStore(t, from)
	put(t, filepath.Join(filepath.Dir(conf), "state", "nodes.json"), "{}")
	file := filepath.Join(dir, "a.tar.zst")
	want(t, CollectorExitConfig, "storage.postgres.maintenance", "en", "backup", "--config", conf, "--out", file)
	want(t, ExitOK, "Backup written", "en", "backup", "--config", conf, "--out", file, "--maintenance-dsn-file", dsn, "--with-calls")
	conf, dsn = host(to, "to")
	want(t, ExitOK, "Restored", "en", "restore", "--config", conf, "--in", file, "--maintenance-dsn-file", dsn)
	want(t, RestoreExitNotEmpty, "AZ-1241", "en", "restore", "--config", conf, "--in", file, "--maintenance-dsn-file", dsn)
	openStore(t, to)
	want(t, CollectorExitRuntime, "AZ-1204", "en", "restore", "--config", conf, "--in", file, "--maintenance-dsn-file", dsn, "--replace", "--yes")
}

// Requirements: 003/FR-020, 003/FR-033
func TestStorageRehydratePostgres(t *testing.T) {
	db, b := pg.NewRoles(t), s3.NewBucket(t)
	path := storageConfig(t, db, true)
	base, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	put(t, path, string(base)+fmt.Sprintf("  archive: {enabled: true, endpoint: %q, region: %s, bucket: %s, prefix: %s, path_style: true, access_key_env: T_W, secret_key_env: T_WS, read_access_key_env: T_R, read_secret_key_env: T_RS}\nstate: {dir: %q}\n",
		b.Endpoint, b.Region, b.Name, b.Prefix, state))
	for k, v := range map[string]string{"T_W": b.WriterKey, "T_WS": b.WriterSecret, "T_R": b.ReaderKey, "T_RS": b.ReaderSecret} {
		t.Setenv(k, v)
	}
	s := openStore(t, db)
	day := storage.DateOf(time.Now()) - 40
	m, err := postgres.OpenMaintenance(t.Context(), postgres.Options{DSN: func(postgres.Role) (string, error) { return db.Maintenance, nil }, WriterRole: db.WriterRole, ReaderRole: db.ReaderRole})
	if err != nil {
		t.Fatal(err)
	}
	err = m.Prepare(t.Context(), day)
	m.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Write(t.Context(), contracttest.Batch(t, 0, day)); err != nil {
		t.Fatal(err)
	}
	want(t, ExitOK, "Archived: "+day.String(), "en", "storage", "maintain", "--config", path)
	want(t, ExitOK, "Loaded: calls of "+day.String()+", 2 rows", "en", "storage", "rehydrate", day.String(), "--config", path)
	want(t, ExitOK, "read back until", "en", "storage", "days", "--config", path)
	if l, err := os.ReadDir(state); err != nil || len(l) != 1 || l[0].Name() != "audit" {
		t.Errorf("the state directory has %v, %v", l, err)
	}
}
