// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package archive_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/archive"
	"github.com/peker-cloud/aztarn/internal/storage/contracttest"
	"github.com/peker-cloud/aztarn/internal/storage/maintain"
	"github.com/peker-cloud/aztarn/internal/storage/sqlite"
	"github.com/peker-cloud/aztarn/internal/testkit/s3"
)

// site is an installation with an open storage and a bucket.
type site struct {
	storage.Writer
	storage.Reader
	m      storage.Maintainer
	reopen func(t *testing.T, d storage.Date) (r storage.Rehydrator, temp string)

	cfg    *config.Config
	env    config.Env
	bucket *s3.Bucket
	clk    clock.Clock
	reg    *metrics.Registry
	events []observe.Event
	out    io.Writer
}

// engine opens the storage of a site; section is its part of the
// configuration.
type engine struct {
	section func(t *testing.T, s *site) string
	open    func(t *testing.T, s *site, days []storage.Date)
}

var engines = map[string]engine{"sqlite": {
	section: func(t *testing.T, _ *site) string {
		return fmt.Sprintf("  backend: sqlite\n  sqlite: {dir: %q}\n", filepath.Join(t.TempDir(), "data"))
	},
	open: func(t *testing.T, s *site, days []storage.Date) {
		o := sqlite.FromConfig(func() *config.Config { return s.cfg }, clock.Real(), metrics.New())
		db, err := sqlite.Open(t.Context(), o, sqlite.StartOptions{Days: days})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := db.Close(); err != nil {
				t.Error(err)
			}
		})
		s.Writer, s.Reader, s.m = db, db, db.Maintenance()
		s.reopen = func(t *testing.T, d storage.Date) (storage.Rehydrator, string) {
			t.Helper()
			r, err := sqlite.OpenRehydrator(t.Context(), o, d)
			if err != nil {
				t.Fatal(err)
			}
			return r, r.Dir()
		}
	},
}}

func eachEngine(t *testing.T, run func(t *testing.T, e engine)) {
	for name, e := range engines {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			run(t, e)
		})
	}
}

const allTypes = "types: [calls, details, minute_aggregates, non_invite_aggregates, non_invite_tx]"

// newSite returns a site with an archive that has the extra settings, and
// the given days prepared.
func newSite(t *testing.T, e engine, extra string, days ...storage.Date) *site {
	t.Helper()
	s := &site{bucket: s3.NewBucket(t), out: t.Output(), reg: metrics.New(), clk: clock.Real()}
	vars := map[string]string{"S3_W": s.bucket.WriterKey, "S3_WS": s.bucket.WriterSecret, "S3_R": s.bucket.ReaderKey, "S3_RS": s.bucket.ReaderSecret}
	s.env = config.Env{Getenv: func(k string) string { return vars[k] }, ReadFile: os.ReadFile, Hostname: func() (string, error) { return "host.example.com", nil }}
	y := fmt.Sprintf(`hep: {sources: [{name: gw-a, addresses: [192.0.2.0/24]}]}
storage:
  disk: {max_bytes: 1GiB, min_free_pct: 1}
  archive:
    {enabled: true, endpoint: %q, region: %s, bucket: %s, prefix: %s, path_style: true, access_key_env: S3_W, secret_key_env: S3_WS,
     read_access_key_env: S3_R, read_secret_key_env: S3_RS, object_tags: {kind: calls}, %s}
`, s.bucket.Endpoint, s.bucket.Region, s.bucket.Name, s.bucket.Prefix, extra) + e.section(t, s)
	var err error
	if s.cfg, err = config.Parse([]byte(y), s.env); err != nil {
		t.Fatal(err)
	}
	e.open(t, s, days)
	return s
}

func (s *site) runner(upload func() (maintain.Archiver, error)) *maintain.Runner {
	return &maintain.Runner{
		Policy: func() storage.Policy { return maintain.PolicyOf(s.cfg) }, Clock: s.clk, Log: slog.New(slog.NewTextHandler(s.out, nil)), Metrics: s.reg,
		Events: func(e observe.Event) { s.events = append(s.events, e); fmt.Fprintf(s.out, "%+v\n", e) }, Archive: upload,
	}
}

// maintain does one run and returns the archived days as "ok" or codes.
func (s *site) maintain(t *testing.T) (uploads []string) {
	t.Helper()
	res, err := s.runner(maintain.UploaderOf(func() *config.Config { return s.cfg }, s.env, s.clk, s.reg)).Run(t.Context(), s.m)
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range res.Jobs {
		if j.Kind == storage.JobArchive {
			uploads = append(uploads, j.Day.String()+" "+string(j.Result)+j.Code)
		} else if j.Result != storage.JobOK {
			t.Errorf("%s %s of %s: %s", j.Kind, j.Type, j.Day, j.Code)
		}
	}
	return uploads
}

func (s *site) days(t *testing.T, d storage.Date) map[storage.DayType]storage.Day {
	t.Helper()
	l, err := s.m.Days(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	out := map[storage.DayType]storage.Day{}
	for _, x := range l {
		if x.Day == d {
			out[x.Type] = x
		}
	}
	return out
}

func (s *site) fill(t *testing.T, d storage.Date, n int) {
	t.Helper()
	for i := range n {
		if err := s.Write(t.Context(), contracttest.Batch(t, i, d)); err != nil {
			t.Fatal(err)
		}
	}
}

func today() storage.Date { return storage.DateOf(time.Now()) }

// get reads an object with the read credentials.
func (s *site) get(t *testing.T, key string) []byte {
	t.Helper()
	if s.bucket.Server == nil {
		t.Skip("reads the objects of the server in memory")
	}
	b := s.bucket.Server.Object(s.bucket.Prefix + "/" + key)
	if b == nil {
		t.Fatalf("no object %s in %q", key, s.bucket.Server.Keys())
	}
	return b
}

func manifestOf(d storage.Date) string { return "v1/manifest/day=" + d.String() + ".json" }

// Requirements: 003/FR-015, 003/FR-017, 003/FR-018, 003/FR-019, 003/FR-024
func TestArchiveDay(t *testing.T) {
	eachEngine(t, func(t *testing.T, e engine) {
		// Not the day before yesterday: it is not complete in the first hour of a day (UTC).
		d, empty := today()-3, today()-4
		s := newSite(t, e, allTypes, d, empty, today())
		s.fill(t, d, 5)
		s.fill(t, today(), 1) // not complete: it is not uploaded
		if got := s.maintain(t); !slices.Equal(got, []string{empty.String() + " ok", d.String() + " ok"}) {
			t.Fatalf("uploads %q", got)
		}
		for typ, x := range s.days(t, d) {
			if typ == storage.TypeQualityMinute || typ == storage.TypeFindingAck || typ == storage.TypeLegLink {
				if x.State == storage.DayArchived || x.ArchivedAt != nil || x.Entry != nil {
					t.Errorf("%s has nothing in the archive: %+v", typ, x)
				}
				continue
			}
			if x.State != storage.DayArchived || x.ArchivedAt == nil || len(x.Checksum) != 32 || len(x.Entry) == 0 {
				t.Errorf("%s: %+v", typ, x)
			}
		}

		var m archive.Manifest
		if err := json.Unmarshal(s.get(t, manifestOf(d)), &m); err != nil {
			t.Fatal(err)
		}
		if m.V != 1 || m.Day != d.String() || m.Schema != 1 || time.Since(m.CreatedAt) > time.Hour {
			t.Errorf("manifest %+v", m)
		}
		rows := map[string]int64{"calls": 10, "details": 10, "additions": 5, "minute_aggregates": 5, "non_invite_aggregates": 5, "non_invite_tx": 5}
		var sent int
		for name, n := range rows {
			x := m.Types[name]
			if x.Rows != n || len(x.Files) != 1 || x.Files[0].Key != fmt.Sprintf("v1/%s/day=%s/part-0000.parquet", name, d) {
				t.Errorf("%s: %+v, want %d rows", name, x, n)
				continue
			}
			b := s.get(t, x.Files[0].Key)
			if int64(len(b)) != x.Files[0].Bytes || string(b[:4]) != "PAR1" {
				t.Errorf("%s: %d bytes", name, len(b))
			}
			sent += len(b)
		}
		if err := json.Unmarshal(s.get(t, manifestOf(empty)), &m); err != nil || m.Types["calls"].Files == nil {
			t.Errorf("manifest of an empty day: %+v, %v", m, err)
		}
		if schema := s.get(t, "v1/schema/call.v1.proto"); !strings.Contains(string(schema), "message CallDetail") {
			t.Errorf("schema %q", schema)
		}

		// The manifest comes last, and nothing is read, listed or deleted.
		var manifest bool
		reqs := s.bucket.Server.Requests()
		for _, r := range reqs {
			if r.AccessKey != s.bucket.WriterKey || r.Op != "PutObject" || r.Tags != "kind=calls" {
				t.Errorf("request %+v", r)
			}
			if strings.Contains(r.Key, d.String()) {
				if manifest {
					t.Errorf("%s was sent after the manifest", r.Key)
				}
				manifest = strings.Contains(r.Key, "/manifest/")
			}
		}
		if got := s.reg.Counter("collector_archive_bytes_total").Value(); got != uint64(sent) {
			t.Errorf("%d bytes counted, want %d", got, sent)
		}

		// An archived day is not sent again.
		if got := s.maintain(t); len(got) != 0 || len(s.bucket.Server.Requests()) != len(reqs) {
			t.Errorf("second run: %q", got)
		}
	})
}

// Requirements: 003/FR-015
func TestArchiveIsOffByDefault(t *testing.T) {
	if a := config.Defaults().Storage.Archive; a.Enabled || len(maintain.PolicyOf(config.Defaults()).Archive) != 0 {
		t.Errorf("the archive is on: %+v", a)
	}
	s := newSite(t, engines["sqlite"], allTypes, today()-3)
	s.fill(t, today()-3, 1)
	s.cfg.Storage.Archive.Enabled = false
	if got := s.maintain(t); len(got) != 0 {
		t.Errorf("uploads %q", got)
	}
	if s.bucket.Server != nil && len(s.bucket.Server.Requests()) != 0 {
		t.Errorf("requests %+v", s.bucket.Server.Requests())
	}
}

// Requirements: 003/FR-018, 003/FR-024
func TestFailedUpload(t *testing.T) {
	eachEngine(t, func(t *testing.T, e engine) {
		d := today() - 3
		s := newSite(t, e, allTypes, d)
		if s.bucket.Server == nil {
			t.Skip("injects failures")
		}
		s.fill(t, d, 2)
		for name, f := range map[string]func(s3.Request) *s3.Fault{
			"a file is refused": func(r s3.Request) *s3.Fault {
				if strings.Contains(r.Key, "/details/") {
					return &s3.Fault{Status: http.StatusForbidden, Code: "AccessDenied"}
				}
				return nil
			},
			"the manifest is refused": func(r s3.Request) *s3.Fault {
				if strings.Contains(r.Key, "/manifest/") {
					return &s3.Fault{Status: http.StatusForbidden, Code: "AccessDenied"}
				}
				return nil
			},
			"the service does not answer": func(s3.Request) *s3.Fault { return &s3.Fault{Drop: true} },
		} {
			s.events = nil
			s.bucket.Server.Fail(f)
			if got := s.maintain(t); !slices.Equal(got, []string{d.String() + " failedAZ-1213"}) {
				t.Errorf("%s: uploads %q", name, got)
			}
			if len(s.events) != 1 || s.events[0].Type != observe.EventArchiveFailed {
				t.Errorf("%s: events %+v", name, s.events)
			}
			for typ, x := range s.days(t, d) {
				if x.State != storage.DayFrozen && typ != storage.TypeFindingAck && typ != storage.TypeLegLink || x.ArchivedAt != nil {
					t.Errorf("%s: %s is %s", name, typ, x.State)
				}
			}
			if s.bucket.Server.Object(s.bucket.Prefix+"/"+manifestOf(d)) != nil {
				t.Errorf("%s: a manifest was stored", name)
			}
		}
		s.bucket.Server.Fail(nil)
		if got := s.maintain(t); !slices.Equal(got, []string{d.String() + " ok"}) {
			t.Errorf("next run: %q", got)
		}
	})
}

// An expired day stays until its archive is confirmed, and is then dropped in
// the same run.
//
// Requirements: 003/FR-015
func TestExpiredDayWaits(t *testing.T) {
	eachEngine(t, func(t *testing.T, e engine) {
		d := today() - 40
		s := newSite(t, e, "types: [calls, details]", d)
		if s.bucket.Server == nil {
			t.Skip("injects failures")
		}
		s.cfg.Storage.Retention.Calls = config.Duration(30 * 24 * time.Hour)
		s.cfg.Storage.Retention.Details = config.Duration(14 * 24 * time.Hour)
		s.fill(t, d, 1)
		s.bucket.Server.Fail(func(s3.Request) *s3.Fault { return &s3.Fault{Status: http.StatusForbidden, Code: "AccessDenied"} })
		s.maintain(t)
		if x := s.days(t, d); x[storage.TypeCall].State != storage.DayFrozen || x[storage.TypeDetail].State != storage.DayFrozen {
			t.Errorf("the day did not wait: %+v", x)
		}
		s.bucket.Server.Fail(nil)
		s.maintain(t)
		if x := s.days(t, d); x[storage.TypeCall].State != storage.DayDropped || x[storage.TypeDetail].State != storage.DayDropped {
			t.Errorf("the day stayed: %+v", x)
		}
	})
}

// A type that is configured later joins the manifest, also when the others
// are no longer stored.
//
// Requirements: 003/FR-017
func TestTypeUploadedLater(t *testing.T) {
	eachEngine(t, func(t *testing.T, e engine) {
		d := today() - 3
		s := newSite(t, e, "types: [details]", d)
		s.fill(t, d, 2)
		s.maintain(t)
		if _, err := s.m.Drop(t.Context(), storage.TypeDetail, d, storage.DropRetention); err != nil {
			t.Fatal(err)
		}
		s.cfg.Storage.Archive.Types = []string{"calls", "details"}
		if got := s.maintain(t); !slices.Equal(got, []string{d.String() + " ok"}) {
			t.Fatalf("uploads %q", got)
		}
		var m archive.Manifest
		if err := json.Unmarshal(s.get(t, manifestOf(d)), &m); err != nil || m.Types["details"].Rows != 4 || m.Types["additions"].Rows != 2 || m.Types["calls"].Rows != 4 {
			t.Errorf("manifest %+v, %v", m, err)
		}
	})
}

// Requirements: 003/FR-018
func TestSpool(t *testing.T) {
	d, dir := today()-3, t.TempDir()
	left := filepath.Join(dir, ".aztarn-archive-left")
	if err := os.WriteFile(left, []byte("of a run that was killed"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newSite(t, engines["sqlite"], allTypes+fmt.Sprintf(", spool_dir: %q", dir), d)
	s.fill(t, d, 3)
	if got := s.maintain(t); !slices.Equal(got, []string{d.String() + " ok"}) {
		t.Errorf("uploads %q", got)
	}
	if l, err := os.ReadDir(dir); err != nil || len(l) != 0 {
		t.Errorf("the spool has %v, %v", l, err)
	}
}

// Another implementation of Parquet reads the files when one is installed.
//
// Requirements: 003/FR-017
func TestIndependentReader(t *testing.T) {
	duckdb, err := exec.LookPath("duckdb")
	if err != nil {
		t.Skip("duckdb is not installed")
	}
	d := today() - 3
	s := newSite(t, engines["sqlite"], allTypes, d)
	s.fill(t, d, 4)
	s.maintain(t)
	for name, want := range map[string]string{
		"calls":   "select count(*) = 8 and count(distinct call_uuid) = 8 and min(start_at)::date = '" + d.String() + "' and min(len(nodes)) >= 0 from ",
		"details": "select count(*) = 8 and min(octet_length(detail)) > 0 from ",
	} {
		p := filepath.Join(t.TempDir(), name+".parquet")
		if err := os.WriteFile(p, s.get(t, fmt.Sprintf("v1/%s/day=%s/part-0000.parquet", name, d)), 0o600); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		out, err := exec.CommandContext(ctx, duckdb, "-csv", "-noheader", "-c", want+"'"+filepath.ToSlash(p)+"'").CombinedOutput()
		cancel()
		if err != nil || strings.TrimSpace(string(out)) != "true" {
			t.Errorf("%s: %s, %v", name, out, err)
		}
	}
}
