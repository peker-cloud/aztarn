// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package archive_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/archive"
	"github.com/peker-cloud/aztarn/internal/storage/contracttest"
	"github.com/peker-cloud/aztarn/internal/storage/maintain"
	"github.com/peker-cloud/aztarn/internal/testkit/s3"
)

// archived returns a site whose day d is archived, and dropped except for
// the kept types.
func archived(t *testing.T, e engine, d storage.Date, keep ...storage.DayType) *site {
	t.Helper()
	s := newSite(t, e, allTypes, d, today())
	s.fill(t, d, 4)
	if got := s.maintain(t); !slices.Equal(got, []string{d.String() + " ok"}) {
		t.Fatalf("uploads %q", got)
	}
	s.drop(t, d, keep...)
	return s
}

// archivedTypes is how many types of days have files in the archive.
const archivedTypes = 5

func (s *site) drop(t *testing.T, d storage.Date, keep ...storage.DayType) {
	t.Helper()
	for _, typ := range storage.DayTypes {
		if !slices.Contains(keep, typ) {
			if _, err := s.m.Drop(t.Context(), typ, d, storage.DropRetention); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// rehydrate brings d back; change alters the settings first.
func (s *site) rehydrate(t *testing.T, d storage.Date, change func(*archive.Rehydration)) (*archive.Rehydrated, error) {
	t.Helper()
	from, err := archive.NewDownloader(s.cfg, s.env, s.clk)
	if err != nil {
		t.Fatal(err)
	}
	store, temp := s.reopen(t, d)
	r := &archive.Rehydration{Day: d, TTL: 48 * time.Hour, Store: store, From: from, TempDir: temp, Limits: maintain.DiskLimits(s.cfg), Clock: s.clk}
	if change != nil {
		change(r)
	}
	res, err := r.Run(t.Context())
	if l, rerr := os.ReadDir(temp); rerr == nil {
		for _, f := range l {
			if strings.HasPrefix(f.Name(), ".aztarn-") {
				t.Errorf("%s was left", f.Name())
			}
		}
	}
	return res, errors.Join(err, store.Close())
}

// rows returns the rows of every stored table of a day.
func (s *site) rows(t *testing.T, d storage.Date) map[string][]string {
	t.Helper()
	out, stored := map[string][]string{}, s.days(t, d)
	for i := range storage.DayTables {
		tab := &storage.DayTables[i]
		if x, ok := stored[tab.Type]; !ok || x.State == storage.DayDropped {
			if err := s.m.ReadDay(t.Context(), tab, d, false, func([]any) error { return nil }); err == nil {
				t.Errorf("%s: reading a day that is not stored gives no error", tab.Name)
			}
			continue
		}
		err := s.m.ReadDay(t.Context(), tab, d, false, func(row []any) error {
			out[tab.Name] = append(out[tab.Name], fmt.Sprintf("%#v", row))
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// An archived day comes back with equal rows, beside a collector that
// writes, and leaves again when its time ends.
//
// Requirements: 003/FR-020, 003/FR-021
func TestRehydrateDay(t *testing.T) {
	eachEngine(t, func(t *testing.T, e engine) {
		d := today() - 3
		s := newSite(t, e, allTypes, d, today())
		s.fill(t, d, 4)
		ref := storage.CallRef{UUID: contracttest.Batch(t, 0, d)[0].(*writeq.CallRecord).UUID}
		before, err := s.ReadCall(t.Context(), ref, access.Everything())
		if err != nil {
			t.Fatal(err)
		}
		rows := s.rows(t, d)
		s.maintain(t)
		sums := s.days(t, d)
		s.drop(t, d)
		if len(s.rows(t, d)["calls"]) != 0 {
			t.Fatal("the day is still stored")
		}

		// The collector keeps writing while the day comes back.
		stop, done := make(chan struct{}), make(chan error, 1)
		go func() {
			for i := 1000; ; i++ { // other calls
				select {
				case <-stop:
					done <- nil
					return
				default:
				}
				if err := s.Write(t.Context(), contracttest.Batch(t, i, today())); err != nil {
					done <- err
					return
				}
			}
		}()
		res, err := s.rehydrate(t, d, nil)
		close(stop)
		if werr := <-done; werr != nil {
			t.Errorf("writing meanwhile: %v", werr)
		}
		if err != nil || len(res.Types) != archivedTypes || res.Bytes == 0 {
			t.Fatalf("%+v, %v", res, err)
		}
		if got := s.rows(t, d); !reflect.DeepEqual(got, rows) {
			t.Errorf("the rows differ:\n%v\n%v", got, rows)
		}
		for typ, x := range s.days(t, d) {
			if typ == storage.TypeQualityMinute || typ == storage.TypeFindingAck || typ == storage.TypeLegLink {
				continue // the archive has none
			}
			if x.Origin != storage.OriginRehydrated || x.ExpiresAt == nil || !x.ExpiresAt.Equal(res.ExpiresAt) || !bytes.Equal(x.Checksum, sums[typ].Checksum) {
				t.Errorf("%s: %+v", typ, x)
			}
		}
		after, err := s.ReadCall(t.Context(), ref, access.Everything())
		if err != nil || after.State != before.State || !reflect.DeepEqual(after.Row, before.Row) || fmt.Sprint(after.Detail) != fmt.Sprint(before.Detail) {
			t.Errorf("the call differs: %v\n%+v\n%+v", err, after, before)
		}
		page, err := s.ListCalls(t.Context(), storage.CallRange{From: d.Time(), To: d.Add(1).Time(), Limit: 100})
		if err != nil || len(page.Rows) != 8 {
			t.Errorf("list: %+v, %v", page, err)
		}

		// A second request loads nothing.
		if res, err := s.rehydrate(t, d, nil); err != nil || len(res.Types) != 0 || len(res.Stored) != archivedTypes {
			t.Errorf("second request: %+v, %v", res, err)
		}

		// It is not archived again, and maintenance drops it when it expires.
		if got := s.maintain(t); len(got) != 0 {
			t.Errorf("uploads %q", got)
		}
		s.clk = clock.NewFake(time.Now().Add(49 * time.Hour))
		if _, err := s.runner(nil).Run(t.Context(), s.m); err != nil {
			t.Fatal(err)
		}
		for typ, x := range s.days(t, d) {
			if typ == storage.TypeQualityMinute || typ == storage.TypeFindingAck || typ == storage.TypeLegLink {
				continue // the archive has none
			}
			if x.State != storage.DayDropped || x.DropReason != storage.DropExpired {
				t.Errorf("%s after its time: %+v", typ, x)
			}
		}

		// The archive still has it.
		s.clk = clock.Real()
		if res, err := s.rehydrate(t, d, nil); err != nil || len(res.Types) != archivedTypes {
			t.Errorf("again: %+v, %v", res, err)
		}
	})
}

// Requirements: 003/FR-020
func TestRehydrateMissingTypes(t *testing.T) {
	eachEngine(t, func(t *testing.T, e engine) {
		d := today() - 3
		s := archived(t, e, d, storage.TypeCall, storage.TypeMinute)
		asked := []storage.DayType{storage.TypeCall, storage.TypeDetail}
		res, err := s.rehydrate(t, d, func(r *archive.Rehydration) { r.Types = asked })
		if err != nil || len(res.Types) != 1 || res.Types[0].Type != storage.TypeDetail || res.Types[0].Rows != 12 || !slices.Equal(res.Stored, []storage.DayType{storage.TypeCall}) {
			t.Fatalf("%+v, %v", res, err)
		}
		x := s.days(t, d)
		if x[storage.TypeCall].Origin != storage.OriginLive || x[storage.TypeDetail].Origin != storage.OriginRehydrated || x[storage.TypeNonInvite].State != storage.DayDropped {
			t.Errorf("days %+v", x)
		}
	})
}

// A day that does not pass every check cannot be read, and what is stored
// does not change.
//
// Requirements: 003/FR-020
func TestRehydrateRefused(t *testing.T) {
	eachEngine(t, func(t *testing.T, e engine) {
		d := today() - 3
		s := archived(t, e, d)
		srv := s.bucket.Server
		if srv == nil {
			t.Skip("changes the objects")
		}
		p := s.bucket.Prefix + "/"
		details, manifest := fmt.Sprintf("%sv1/details/day=%s/part-0000.parquet", p, d), p+manifestOf(d)
		edit := func(key string, f func([]byte) []byte) func(*archive.Rehydration) {
			return func(*archive.Rehydration) { srv.Set(key, f(slices.Clone(srv.Object(key)))) }
		}
		change := func(f func(*archive.Manifest)) func(*archive.Rehydration) {
			return edit(manifest, func(b []byte) []byte {
				var m archive.Manifest
				err := json.Unmarshal(b, &m)
				f(&m)
				out, err2 := json.Marshal(m)
				if err := errors.Join(err, err2); err != nil {
					t.Error(err)
				}
				return out
			})
		}
		was := map[string][]byte{}
		for _, k := range []string{details, manifest} {
			was[k] = srv.Object(k)
		}
		for name, c := range map[string]struct {
			day    storage.Date
			change func(*archive.Rehydration)
			code   errcode.Code
		}{
			"one changed byte":       {d, edit(details, func(b []byte) []byte { b[len(b)/2] ^= 1; return b }), errcode.StorageArchiveMismatch},
			"a longer file":          {d, edit(details, func(b []byte) []byte { return append(b, 0) }), errcode.StorageArchiveMismatch},
			"a shorter file":         {d, edit(details, func(b []byte) []byte { return b[1:] }), errcode.StorageArchiveMismatch},
			"another content":        {d, change(func(m *archive.Manifest) { m.Types["calls"] = m.Types["non_invite_tx"] }), errcode.StorageArchiveMismatch},
			"an unknown version":     {d, change(func(m *archive.Manifest) { m.V = 2 }), errcode.StorageArchiveMismatch},
			"a manifest of another":  {d, change(func(m *archive.Manifest) { m.Day = "2026-01-01" }), errcode.StorageArchiveMismatch},
			"a key outside":          {d, change(func(m *archive.Manifest) { m.Types["calls"].Files[0].Key = "../other" }), errcode.StorageArchiveMismatch},
			"no manifest of the day": {d - 1, func(*archive.Rehydration) {}, errcode.StorageNotArchived},
			"no free space": {d, func(r *archive.Rehydration) {
				r.Limits.MinFreePct = 10
				r.Free = func() (storage.Volume, error) { return storage.Volume{Free: 100 << 20, Total: 1000 << 20}, nil }
			}, errcode.StorageNoSpace},
			"the size limit": {d, func(r *archive.Rehydration) { r.Limits.MaxBytes = 1 }, errcode.StorageNoSpace},
			"a file is denied": {d, func(*archive.Rehydration) {
				srv.Fail(func(r s3.Request) *s3.Fault {
					if r.Key == details {
						return &s3.Fault{Status: http.StatusForbidden, Code: "AccessDenied"}
					}
					return nil
				})
			}, errcode.StorageArchiveMismatch},
		} {
			_, err := s.rehydrate(t, c.day, c.change)
			if !errcode.Is(err, c.code) {
				t.Errorf("%s: %v, want %s", name, err, c.code.ID())
			}
			for typ, x := range s.days(t, d) {
				if x.State != storage.DayDropped {
					t.Errorf("%s: %s is %s", name, typ, x.State)
				}
			}
			if got := s.rows(t, d); len(got) != 0 {
				t.Errorf("%s: tables %v can be read", name, slices.Collect(maps.Keys(got)))
			}
			srv.Fail(nil)
			for k, b := range was {
				srv.Set(k, b)
			}
		}
		if res, err := s.rehydrate(t, d, nil); err != nil || len(res.Types) != archivedTypes {
			t.Errorf("unchanged again: %+v, %v", res, err)
		}
	})
}

// Requirements: 003/FR-019, 003/FR-020
func TestReadCredentials(t *testing.T) {
	d := today() - 3
	s := archived(t, engines["sqlite"], d)
	if s.bucket.Server != nil {
		if _, err := s.rehydrate(t, d, nil); err != nil {
			t.Fatal(err)
		}
		reads := 0
		for _, r := range s.bucket.Server.Requests() {
			if r.Op == "GetObject" {
				reads++
			}
			if (r.Op == "GetObject") != (r.AccessKey == s.bucket.ReaderKey) {
				t.Errorf("request %+v", r)
			}
		}
		if reads != 7 {
			t.Errorf("%d reads, want the manifest and 6 files", reads)
		}
	}
	s.cfg.Storage.Archive.ReadAccessKeyEnv = ""
	if _, err := archive.NewDownloader(s.cfg, s.env, s.clk); !errors.Is(err, archive.ErrNoReadCredentials) {
		t.Errorf("without read credentials: %v", err)
	}
}
